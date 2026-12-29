package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type TopUp struct {
	Id     int     `json:"id"`
	UserId int     `json:"user_id" gorm:"index"`
	Amount int64   `json:"amount"`
	Quota  int64   `json:"quota" gorm:"type:int"`
	Money  float64 `json:"money"`
	// Exact wallet credit agreed at checkout. NULL keeps legacy orders on their
	// provider-specific conversion path.
	CreditQuota *int `json:"-" gorm:"type:bigint"`
	// Display amount when legacy Amount cannot represent fractional units.
	FractionalUnits *float64 `json:"-"`
	// Stripe can store credited units in Money for older fulfillment nodes.
	CheckoutMoney   *float64 `json:"-"`
	TradeNo         string   `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string   `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string   `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	CreateTime      int64    `json:"create_time"`
	CompleteTime    int64    `json:"complete_time"`
	Status          string   `json:"status"`
}

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	PaymentMethodBalance      = "balance"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	PaymentProviderBalance      = "balance"
)

var (
	ErrPaymentMethodMismatch    = errors.New("payment method mismatch")
	ErrTopUpNotFound            = errors.New("topup not found")
	ErrTopUpStatusInvalid       = errors.New("topup status invalid")
	ErrInvalidTopUpQuota        = errors.New("invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  = errors.New("top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded = errors.New("wallet quota limit exceeded")
	ErrTopUpAmountMismatch      = errors.New("topup amount mismatch")
	ErrTopUpQuotaInvalid        = ErrInvalidTopUpQuota
	ErrUserQuotaOverflow        = ErrWalletQuotaLimitExceeded
)

// creditedQuota returns the wallet quota a completed order adds. Without a snapshot, Creem orders
// store the product quota in Amount, Stripe orders store the charged amount
// after the group ratio in Money, and the other providers store purchased
// units in Amount.
//
// Orders created before PaymentProvider existed need care. Stripe and Creem
// both used "ref_" trade numbers, and early Creem orders left PaymentMethod
// empty, so a "ref_" order without a native PaymentMethod is ambiguous and
// fails closed. Legacy epay orders ("USR" trade numbers) could carry any
// PaymentMethod, including "stripe" or "creem", so PaymentMethod only selects
// a native provider for "ref_" orders.
func (topUp *TopUp) creditedQuota() (int, error) {
	if topUp.Quota > 0 {
		if topUp.Quota > int64(common.MaxWalletQuota) {
			return 0, ErrInvalidTopUpQuota
		}
		return int(topUp.Quota), nil
	}
	if topUp.Quota < 0 {
		return 0, ErrInvalidTopUpQuota
	}
	if topUp.CreditQuota != nil {
		if *topUp.CreditQuota <= 0 || *topUp.CreditQuota > common.MaxWalletQuota {
			return 0, ErrInvalidTopUpQuota
		}
		return *topUp.CreditQuota, nil
	}
	provider := topUp.PaymentProvider
	if provider == "" && strings.HasPrefix(topUp.TradeNo, "ref_") {
		if topUp.PaymentMethod != PaymentMethodCreem && topUp.PaymentMethod != PaymentMethodStripe {
			return 0, ErrInvalidTopUpQuota
		}
		provider = topUp.PaymentMethod
	}

	quotaPerUnit := common.GetQuotaPerUnit()
	quotaPerUnitValid := quotaPerUnit > 0 && !math.IsInf(quotaPerUnit, 0)
	var amount decimal.Decimal
	switch provider {
	case PaymentProviderCreem:
		if topUp.Amount <= 0 {
			return 0, ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromInt(topUp.Amount)
	case PaymentProviderStripe:
		if !quotaPerUnitValid || !(topUp.Money > 0) || math.IsInf(topUp.Money, 0) {
			return 0, ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(quotaPerUnit))
	default:
		if !quotaPerUnitValid || topUp.Amount <= 0 {
			return 0, ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(quotaPerUnit))
	}

	quota, err := common.WalletQuotaFromDecimalStrict(amount)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

// PaymentAmount returns the price at checkout, before any Stripe promotion codes.
func (topUp *TopUp) PaymentAmount() float64 {
	if topUp.CheckoutMoney != nil {
		return *topUp.CheckoutMoney
	}
	return topUp.Money
}

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletQuota - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]any) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]any, len(updates)+1)
	maps.Copy(updateFields, updates)
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

// creditGiftQuota atomically enforces both the wallet ceiling and the user's
// gift-credit cap. A separate read/check can race when different codes are
// redeemed concurrently.
func creditGiftQuota(tx *gorm.DB, userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}
	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ? AND (quota_cap IS NULL OR quota + ? <= quota_cap)", userId, maxCurrentQuota, creditedQuota).
		Update("quota", gorm.Expr("quota + ?", creditedQuota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var user struct {
		Quota    int
		QuotaCap *int
	}
	if err := tx.Model(&User{}).Select("quota", "quota_cap").Where("id = ?", userId).Take(&user).Error; err != nil {
		return err
	}
	if user.QuotaCap != nil {
		if user.Quota > *user.QuotaCap ||
			(user.Quota <= maxCurrentQuota && user.Quota+creditedQuota > *user.QuotaCap) ||
			(user.Quota > maxCurrentQuota && creditedQuota > *user.QuotaCap-user.Quota) {
			return ErrQuotaCapExceeded
		}
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return errors.New("gift quota update was not applied")
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	order, _ := FindTopUpByTradeNo(tradeNo)
	return order
}

// FindTopUpByTradeNo returns (nil, nil) for a missing order and
// preserves database errors so webhook callers can request redelivery.
func FindTopUpByTradeNo(tradeNo string) (*TopUp, error) {
	if tradeNo == "" {
		return nil, nil
	}
	var order TopUp
	err := DB.Where("trade_no = ?", tradeNo).First(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

func resolveTopUpQuota(topUp *TopUp) (int, error) {
	return topUp.creditedQuota()
}

func updateCompletedTopUpQuotaCache(userID int, quota int) {
	syncCreditUserQuotaCache(userID, quota, "completed topup")
}

func Recharge(referenceId string, customerId string, callerIp string) (err error) {
	return rechargeStripe(referenceId, customerId, nil, callerIp)
}

// RechargeStripeVerified rejects a signed payment notification when its paid
// amount differs from the server-side checkout snapshot.
func RechargeStripeVerified(referenceId, customerId, paidAmount string, callerIp string) error {
	return rechargeStripe(referenceId, customerId, &paidAmount, callerIp)
}

func rechargeStripe(referenceId, customerId string, paidAmount *string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTopUpNotFound
			}
			return err
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		// Stripe can retry a successful checkout if its acknowledgement was lost.
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if paidAmount != nil {
			paid, parseErr := decimal.NewFromString(*paidAmount)
			if parseErr != nil || !paid.Equal(decimal.NewFromFloat(topUp.PaymentAmount()).Round(2)) {
				return ErrTopUpAmountMismatch
			}
		}
		quotaToAdd, err = resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err = tx.Save(topUp).Error; err != nil {
			return err
		}
		if err = creditTopUpQuota(tx, topUp.UserId, quotaToAdd, map[string]any{
			"stripe_customer": customerId,
		}); err != nil {
			return err
		}

		completed = true
		return nil
	})

	if err != nil {
		return err
	}
	if !completed {
		return nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "stripe topup")
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{
		"quota": logger.FormatQuota(quotaToAdd), "amount": topUp.PaymentAmount(),
	}), callerIp, topUp.PaymentMethod, PaymentMethodStripe)

	return nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	cutoff := topUpQueryCutoff()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, cutoff).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ? AND create_time >= ?", userId, cutoff).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, topUpQueryCutoff())
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgTopupSearchFailed, nil)
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgTopupSearchFailed, nil)
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgTopupSearchFailed, nil)
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgTopupSearchFailed, nil)
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return common.NewMessage("Order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var payMoney float64
	var paymentMethod string
	var completed bool

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return common.NewMessage("Top-up order does not exist")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return common.NewMessage("Order is not pending payment and cannot be completed")
		}

		quotaToAdd, err := resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		userId = topUp.UserId
		payMoney = topUp.PaymentAmount()
		paymentMethod = topUp.PaymentMethod
		completed = true
		return nil
	})

	if err != nil {
		return err
	}
	if !completed {
		return nil
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, common.LogText("manual topup"))
	RecordTopupLog(userId, common.NewMessage("Administrator completed the order, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", payMoney)}), callerIp, paymentMethod, "admin")
	return nil
}

func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string) (bool, error) {
	return rechargeEpay(tradeNo, actualPaymentMethod, nil, callerIp)
}

func RechargeEpayVerified(tradeNo string, actualPaymentMethod string, paidMoney string, callerIp string) (bool, error) {
	return rechargeEpay(tradeNo, actualPaymentMethod, &paidMoney, callerIp)
}

func rechargeEpay(tradeNo string, actualPaymentMethod string, paidMoney *string, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if paidMoney != nil {
			paidAmount, parseErr := decimal.NewFromString(*paidMoney)
			if parseErr != nil || !paidAmount.Equal(decimal.NewFromFloat(topUp.Money).Round(2)) {
				return ErrTopUpAmountMismatch
			}
		}

		quotaToAdd, err = resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}
		if actualPaymentMethod != "" {
			topUp.PaymentMethod = actualPaymentMethod
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		completed = true
		return nil
	})
	if err != nil {
		common.SysError("epay topup failed: " + err.Error())
		return false, err
	}
	if !completed {
		return alreadyDone, nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "epay topup")
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	var completed bool
	var emailUpdated bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}
		quotaToAdd, err = resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err = tx.Save(topUp).Error; err != nil {
			return err
		}

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]any{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			var user User
			if err := lockForUpdate(tx).Select("email").Where("id = ?", topUp.UserId).First(&user).Error; err != nil {
				return err
			}
			if user.Email == "" {
				updateFields["email"] = customerEmail
				emailUpdated = true
			}
		}
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, updateFields); err != nil {
			return err
		}

		completed = true
		return nil
	})

	if err != nil {
		common.SysError(common.LogText("creem topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	if !completed {
		return nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "creem topup")
	if emailUpdated {
		if err := updateUserEmailCache(topUp.UserId, customerEmail); err != nil {
			common.SysError(fmt.Sprintf("failed to update completed topup email cache: user_id=%d error=%v", topUp.UserId, err))
		}
	}
	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Creem", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodCreem)

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		completed = true
		return nil
	})

	if err != nil {
		common.SysError(common.LogText("waffo topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	if !completed {
		return nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "waffo topup")
	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodWaffo)

	return nil
}

func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = resolveTopUpQuota(topUp)
		if err != nil {
			return err
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		completed = true
		return nil
	})

	if err != nil {
		common.SysError(common.LogText("waffo pancake topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	if !completed {
		return nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, "waffo pancake topup")
	RecordLog(topUp.UserId, LogTypeTopup, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo Pancake", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}))

	return nil
}
