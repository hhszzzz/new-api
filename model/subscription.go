package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/samber/hot"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Subscription duration units
const (
	SubscriptionDurationYear   = "year"
	SubscriptionDurationMonth  = "month"
	SubscriptionDurationDay    = "day"
	SubscriptionDurationHour   = "hour"
	SubscriptionDurationCustom = "custom"
)

// Subscription quota reset period
const (
	SubscriptionResetNever   = "never"
	SubscriptionResetDaily   = "daily"
	SubscriptionResetWeekly  = "weekly"
	SubscriptionResetMonthly = "monthly"
	SubscriptionResetCustom  = "custom"
)

// User subscription status
const (
	SubscriptionStatusActive    = "active"
	SubscriptionStatusPaused    = "paused"
	SubscriptionStatusExpired   = "expired"
	SubscriptionStatusCancelled = "cancelled"
)

// Rolling usage window spans. A window opens on the first request after the
// previous window closed and lasts for the full span.
const (
	SubscriptionWindow5hSeconds     int64 = 5 * 60 * 60
	SubscriptionWindowWeeklySeconds int64 = 7 * 24 * 60 * 60
)

var (
	ErrSubscriptionOrderNotFound      = errors.New("subscription order not found")
	ErrSubscriptionOrderStatusInvalid = errors.New("subscription order status invalid")
	ErrSubscriptionNotActive          = errors.New("订阅当前不是生效状态")
	ErrSubscriptionNotPaused          = errors.New("订阅当前不是暂停状态")
)

const (
	subscriptionPlanCacheNamespace     = "new-api:subscription_plan:v1"
	subscriptionPlanInfoCacheNamespace = "new-api:subscription_plan_info:v1"
)

var (
	subscriptionPlanCacheOnce     sync.Once
	subscriptionPlanInfoCacheOnce sync.Once

	subscriptionPlanCache     *cachex.HybridCache[SubscriptionPlan]
	subscriptionPlanInfoCache *cachex.HybridCache[SubscriptionPlanInfo]
)

func subscriptionPlanCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_TTL", 300)
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanInfoCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_TTL", 120)
	if ttlSeconds <= 0 {
		ttlSeconds = 120
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_CAP", 5000)
	if capacity <= 0 {
		capacity = 5000
	}
	return capacity
}

func subscriptionPlanInfoCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_CAP", 10000)
	if capacity <= 0 {
		capacity = 10000
	}
	return capacity
}

func getSubscriptionPlanCache() *cachex.HybridCache[SubscriptionPlan] {
	subscriptionPlanCacheOnce.Do(func() {
		ttl := subscriptionPlanCacheTTL()
		subscriptionPlanCache = cachex.NewHybridCache[SubscriptionPlan](cachex.HybridCacheConfig[SubscriptionPlan]{
			Namespace: cachex.Namespace(subscriptionPlanCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlan]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlan] {
				return hot.NewHotCache[string, SubscriptionPlan](hot.LRU, subscriptionPlanCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanCache
}

func getSubscriptionPlanInfoCache() *cachex.HybridCache[SubscriptionPlanInfo] {
	subscriptionPlanInfoCacheOnce.Do(func() {
		ttl := subscriptionPlanInfoCacheTTL()
		subscriptionPlanInfoCache = cachex.NewHybridCache[SubscriptionPlanInfo](cachex.HybridCacheConfig[SubscriptionPlanInfo]{
			Namespace: cachex.Namespace(subscriptionPlanInfoCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlanInfo]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlanInfo] {
				return hot.NewHotCache[string, SubscriptionPlanInfo](hot.LRU, subscriptionPlanInfoCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanInfoCache
}

func subscriptionPlanCacheKey(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

// InvalidateSubscriptionPlanCache drops a plan written on this node from the
// cache and tells the other nodes to drop their copies.
func InvalidateSubscriptionPlanCache(planId int) {
	if planId <= 0 {
		return
	}
	cache := getSubscriptionPlanCache()
	_, _ = cache.DeleteMany([]string{subscriptionPlanCacheKey(planId)})
	infoCache := getSubscriptionPlanInfoCache()
	_ = infoCache.Purge()
	BumpSyncTopic(SyncTopicSubscriptionPlans)
}

// PurgeSubscriptionPlanCache drops every cached plan, so the next reads load
// them from the database.
func PurgeSubscriptionPlanCache() error {
	if err := getSubscriptionPlanCache().Purge(); err != nil {
		return err
	}
	return getSubscriptionPlanInfoCache().Purge()
}

// Subscription plan
type SubscriptionPlan struct {
	Id int `json:"id"`

	Title    string `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle string `json:"subtitle" gorm:"type:varchar(255);default:''"`

	// Display money amount (follow existing code style: float64 for money)
	PriceAmount float64 `json:"price_amount" gorm:"type:decimal(10,6);not null;default:0"`
	Currency    string  `json:"currency" gorm:"type:varchar(8);not null;default:'USD'"`

	DurationUnit  string `json:"duration_unit" gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue int    `json:"duration_value" gorm:"type:int;not null;default:1"`
	CustomSeconds int64  `json:"custom_seconds" gorm:"type:bigint;not null;default:0"`

	Enabled   bool `json:"enabled" gorm:"default:true"`
	SortOrder int  `json:"sort_order" gorm:"type:int;default:0"`
	// Purchasable controls whether users can see and purchase the plan. A nil
	// value keeps existing rows publicly purchasable after migration, while an
	// enabled non-purchasable plan remains available for administrator grants.
	Purchasable *bool `json:"purchasable"`

	AllowBalancePay *bool `json:"allow_balance_pay"`

	// Allow falling back to wallet balance after subscription quota is exhausted (empty = true)
	AllowWalletOverflow *bool `json:"allow_wallet_overflow"`

	StripePriceId         string `json:"stripe_price_id" gorm:"type:varchar(128);default:''"`
	CreemProductId        string `json:"creem_product_id" gorm:"type:varchar(128);default:''"`
	WaffoPancakeProductId string `json:"waffo_pancake_product_id" gorm:"type:varchar(128);default:''"`

	// Max purchases per user (0 = unlimited)
	MaxPurchasePerUser int `json:"max_purchase_per_user" gorm:"type:int;default:0"`

	// Upgrade user group after purchase (empty = no change)
	UpgradeGroup string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`

	// Downgrade user group on expiry (empty = revert to the group held before purchase)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	// Total quota (amount in quota units, 0 = unlimited)
	TotalAmount int64 `json:"total_amount" gorm:"type:bigint;not null;default:0"`

	// Quota reset period for plan
	QuotaResetPeriod        string `json:"quota_reset_period" gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64  `json:"quota_reset_custom_seconds" gorm:"type:bigint;default:0"`

	// Rolling usage windows on top of the total quota (0 = no limit). Each
	// window opens on the first request after the previous one closed.
	Quota5hAmount     int64 `json:"quota_5h_amount" gorm:"column:quota_5h_amount;type:bigint;not null;default:0"`
	QuotaWeeklyAmount int64 `json:"quota_weekly_amount" gorm:"type:bigint;not null;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (p *SubscriptionPlan) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	p.CreatedAt = now
	p.UpdatedAt = now
	return nil
}

func (p *SubscriptionPlan) BeforeUpdate(tx *gorm.DB) error {
	p.UpdatedAt = common.GetTimestamp()
	return nil
}

func (p *SubscriptionPlan) NormalizeDefaults() {
	if p.Purchasable == nil {
		p.Purchasable = common.GetPointer(true)
	}
	if p.AllowBalancePay == nil {
		p.AllowBalancePay = common.GetPointer(true)
	}
	if p.AllowWalletOverflow == nil {
		p.AllowWalletOverflow = common.GetPointer(true)
	}
}

func (p *SubscriptionPlan) IsPurchasable() bool {
	return p != nil && (p.Purchasable == nil || *p.Purchasable)
}

func ValidateSubscriptionPlanPurchase(plan *SubscriptionPlan) error {
	if plan == nil {
		return i18n.NewError(i18n.MsgSubscriptionPlanNotFound, nil)
	}
	if !plan.Enabled {
		return i18n.NewError(i18n.MsgSubscriptionNotEnabled, nil)
	}
	if !plan.IsPurchasable() {
		return i18n.NewError(i18n.MsgSubscriptionAdminAssignOnly, nil)
	}
	return nil
}

// Subscription order (payment -> webhook -> create UserSubscription)
type SubscriptionOrder struct {
	Id     int     `json:"id"`
	UserId int     `json:"user_id" gorm:"index"`
	PlanId int     `json:"plan_id" gorm:"index"`
	Money  float64 `json:"money"`

	TradeNo         string `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	Status          string `json:"status"`
	CreateTime      int64  `json:"create_time"`
	CompleteTime    int64  `json:"complete_time"`

	ProviderPayload string `json:"provider_payload" gorm:"type:text"`
}

func (o *SubscriptionOrder) Insert() error {
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	return DB.Create(o).Error
}

func (o *SubscriptionOrder) Update() error {
	return DB.Save(o).Error
}

func GetSubscriptionOrderByTradeNo(tradeNo string) *SubscriptionOrder {
	if tradeNo == "" {
		return nil
	}
	var order SubscriptionOrder
	if err := DB.Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
		return nil
	}
	return &order
}

// User subscription instance
type UserSubscription struct {
	Id     int `json:"id"`
	UserId int `json:"user_id" gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId int `json:"plan_id" gorm:"index"`

	AmountTotal int64 `json:"amount_total" gorm:"type:bigint;not null;default:0"`
	AmountUsed  int64 `json:"amount_used" gorm:"type:bigint;not null;default:0"`

	StartTime int64  `json:"start_time" gorm:"bigint"`
	EndTime   int64  `json:"end_time" gorm:"bigint;index;index:idx_user_sub_active,priority:3"`
	Status    string `json:"status" gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2"` // active/expired/cancelled

	Source string `json:"source" gorm:"type:varchar(32);default:'order'"` // order/admin
	// SourceNote records why an administrator assigned the subscription.
	SourceNote string `json:"source_note" gorm:"type:varchar(255);default:''"`

	LastResetTime int64 `json:"last_reset_time" gorm:"type:bigint;default:0"`
	NextResetTime int64 `json:"next_reset_time" gorm:"type:bigint;default:0;index"`

	UpgradeGroup  string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`
	PrevUserGroup string `json:"prev_user_group" gorm:"type:varchar(64);default:''"`

	// Downgrade target group on expiry (snapshot from plan; empty = revert to PrevUserGroup)
	DowngradeGroup string `json:"downgrade_group" gorm:"type:varchar(64);default:''"`

	// Whether wallet fallback is allowed after this subscription's quota is exhausted (snapshot from plan)
	AllowWalletOverflow bool `json:"allow_wallet_overflow"`

	// Rolling usage windows (snapshot from plan, 0 amount = no limit). Used
	// counts and window end times are tracked per subscription.
	Window5hAmount  int64 `json:"window_5h_amount" gorm:"column:window_5h_amount;type:bigint;not null;default:0"`
	Window5hUsed    int64 `json:"window_5h_used" gorm:"column:window_5h_used;type:bigint;not null;default:0"`
	Window5hEndTime int64 `json:"window_5h_end_time" gorm:"column:window_5h_end_time;type:bigint;not null;default:0"`
	WeeklyAmount    int64 `json:"weekly_amount" gorm:"type:bigint;not null;default:0"`
	WeeklyUsed      int64 `json:"weekly_used" gorm:"type:bigint;not null;default:0"`
	WeeklyEndTime   int64 `json:"weekly_end_time" gorm:"type:bigint;not null;default:0"`

	// PausedAt is set while the subscription is paused by an administrator.
	PausedAt int64 `json:"paused_at" gorm:"type:bigint;not null;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
	// PolicyChanged is an in-memory commit hint for callers that must publish
	// the post-transaction user policy. It is never stored or returned.
	PolicyChanged bool `json:"-" gorm:"-:all"`
}

func (s *UserSubscription) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	s.CreatedAt = now
	s.UpdatedAt = now
	return nil
}

func (s *UserSubscription) BeforeUpdate(tx *gorm.DB) error {
	s.UpdatedAt = common.GetTimestamp()
	return nil
}

type SubscriptionSummary struct {
	Subscription *UserSubscription `json:"subscription"`
}

type SubscriptionResetResult struct {
	PlanId           int    `json:"plan_id"`
	MatchedCount     int    `json:"matched_count"`
	ResetCount       int    `json:"reset_count"`
	UserCount        int    `json:"user_count"`
	AdvanceResetTime bool   `json:"advance_reset_time"`
	PlanTitle        string `json:"-"`
	AffectedUserIds  []int  `json:"-"`
}

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		if int64(plan.DurationValue) > math.MaxInt32 {
			return 0, errors.New("duration_value is too large")
		}
		end := start.AddDate(plan.DurationValue, 0, 0)
		if end.Unix() <= start.Unix() {
			return 0, errors.New("subscription end time overflow")
		}
		return end.Unix(), nil
	case SubscriptionDurationMonth:
		if int64(plan.DurationValue) > math.MaxInt32 {
			return 0, errors.New("duration_value is too large")
		}
		end := start.AddDate(0, plan.DurationValue, 0)
		if end.Unix() <= start.Unix() {
			return 0, errors.New("subscription end time overflow")
		}
		return end.Unix(), nil
	case SubscriptionDurationDay:
		if int64(plan.DurationValue) > (math.MaxInt64/int64(time.Second))/(24*60*60) {
			return 0, errors.New("duration_value is too large")
		}
		seconds := int64(plan.DurationValue) * 24 * 60 * 60
		return start.Add(time.Duration(seconds) * time.Second).Unix(), nil
	case SubscriptionDurationHour:
		if int64(plan.DurationValue) > (math.MaxInt64/int64(time.Second))/(60*60) {
			return 0, errors.New("duration_value is too large")
		}
		seconds := int64(plan.DurationValue) * 60 * 60
		return start.Add(time.Duration(seconds) * time.Second).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		if plan.CustomSeconds > math.MaxInt64/int64(time.Second) {
			return 0, errors.New("custom_seconds is too large")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		if plan.QuotaResetCustomSeconds > math.MaxInt64/int64(time.Second) {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

func GetSubscriptionPlanById(id int) (*SubscriptionPlan, error) {
	return getSubscriptionPlanByIdTx(nil, id)
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	key := subscriptionPlanCacheKey(id)
	if key != "" {
		if cached, found, err := getSubscriptionPlanCache().Get(key); err == nil && found {
			cached.NormalizeDefaults()
			return &cached, nil
		}
	}
	var plan SubscriptionPlan
	query := DB
	if tx != nil {
		query = tx
	}
	if err := query.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	plan.NormalizeDefaults()
	_ = getSubscriptionPlanCache().SetWithTTL(key, plan, subscriptionPlanCacheTTL())
	return &plan, nil
}

func CountUserSubscriptionsByPlan(userId int, planId int) (int64, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, planId).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var user User
	if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
		return "", err
	}
	return strings.TrimSpace(user.Group), nil
}

func addSubscriptionGroupMembershipTx(tx *gorm.DB, userId int, group string) (bool, bool, error) {
	group = strings.TrimSpace(group)
	if tx == nil || userId <= 0 || group == "" {
		return false, false, nil
	}
	var memberships []UserGroupMembership
	if err := lockForUpdate(tx).
		Where("user_id = ?", userId).
		Order("sort_order asc, id asc").
		Find(&memberships).Error; err != nil {
		if policyTableMissing(err) {
			return false, false, nil
		}
		return false, true, err
	}

	// A migrated installation can have the policy table before its existing
	// users have been backfilled. Materialize the old primary group first so
	// assigning a subscription never silently discards that authorization.
	membershipChanged := false
	if len(memberships) == 0 {
		legacyGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return false, true, err
		}
		legacyGroups := legacyUserGroups(legacyGroup)
		manual := true
		legacyMembership := UserGroupMembership{
			UserId:    userId,
			GroupName: legacyGroups[0],
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&legacyMembership).Error; err != nil {
			return false, true, err
		}
		memberships = append(memberships, legacyMembership)
		membershipChanged = true
	}

	for _, existing := range memberships {
		if existing.GroupName == group {
			// 手动分配与订阅授予互斥：该分组已由管理员手动分配时，不允许再绑定订阅，
			// 否则“订阅独占计费”与“手动分组可用余额”两条规则会同时命中同一用户。
			if existing.Manual != nil && *existing.Manual {
				return false, true, fmt.Errorf("分组 %s 已由管理员手动分配，无法绑定订阅；请先移除该分组后再绑定", group)
			}
			return membershipChanged, true, nil
		}
	}
	manual := false
	sortOrder := memberships[len(memberships)-1].SortOrder + 1
	membership := UserGroupMembership{UserId: userId, GroupName: group, SortOrder: sortOrder, Manual: &manual}
	if err := tx.Create(&membership).Error; err != nil {
		return false, true, err
	}
	return true, true, nil
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	// Nothing to do if neither an explicit downgrade target nor an upgrade snapshot exists.
	if downgradeGroup == "" && upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	// If another active upgraded subscription exists, keep the current group.
	var activeSub UserSubscription
	activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group = ?",
		sub.UserId, "active", now, sub.Id, upgradeGroup).
		Order("end_time desc, id desc").
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
		return "", nil
	}
	// Determine the downgrade target: an explicit downgrade group takes precedence,
	// otherwise revert to the group held before purchase (legacy behavior).
	target := downgradeGroup
	if target == "" {
		// Legacy behavior: only revert when the subscription actually elevated the user.
		if currentGroup != upgradeGroup {
			return "", nil
		}
		target = strings.TrimSpace(sub.PrevUserGroup)
	}
	if target == "" || target == currentGroup {
		return "", nil
	}
	if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
		Update("group", target).Error; err != nil {
		return "", err
	}
	return target, nil
}

// applySubscriptionDowngradeMembershipTx makes an explicit downgrade group
// the user's primary, durable membership after the subscription grant ends.
// Existing manual memberships are preserved; a subscription-only target is
// promoted to manual so a later unrelated subscription cannot remove it.
func applySubscriptionDowngradeMembershipTx(tx *gorm.DB, userId int, group string) (bool, error) {
	group = strings.TrimSpace(group)
	if tx == nil || userId <= 0 || group == "" {
		return false, errors.New("invalid subscription downgrade membership")
	}

	changed := false
	var memberships []UserGroupMembership
	if err := lockForUpdate(tx).
		Where("user_id = ?", userId).
		Order("sort_order asc, id asc").
		Find(&memberships).Error; err != nil {
		return false, err
	}
	if len(memberships) == 0 {
		legacyGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return false, err
		}
		legacyGroups := legacyUserGroups(legacyGroup)
		manual := true
		membership := UserGroupMembership{
			UserId:    userId,
			GroupName: legacyGroups[0],
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&membership).Error; err != nil {
			return false, err
		}
		memberships = append(memberships, membership)
		changed = true
	}

	targetFound := false
	for i := range memberships {
		if memberships[i].GroupName != group {
			continue
		}
		targetFound = true
		if memberships[i].Manual != nil && !*memberships[i].Manual {
			if err := tx.Model(&UserGroupMembership{}).Where("id = ?", memberships[i].Id).
				Update("manual", true).Error; err != nil {
				return false, err
			}
			changed = true
		}
		break
	}
	if !targetFound {
		manual := true
		membership := UserGroupMembership{
			UserId:    userId,
			GroupName: group,
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Create(&membership).Error; err != nil {
			return false, err
		}
		memberships = append(memberships, membership)
		changed = true
	}

	nextOrder := 1
	for i := range memberships {
		desiredOrder := nextOrder
		if memberships[i].GroupName == group {
			desiredOrder = 0
		} else {
			nextOrder++
		}
		if memberships[i].SortOrder == desiredOrder {
			continue
		}
		if err := tx.Model(&UserGroupMembership{}).Where("id = ?", memberships[i].Id).
			Update("sort_order", desiredOrder).Error; err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func reconcileSubscriptionGroupMembershipTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, bool, error) {
	if tx == nil || sub == nil {
		return "", false, errors.New("invalid subscription group reconcile args")
	}
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	if upgradeGroup == "" && downgradeGroup == "" {
		return "", false, nil
	}
	// Match policy edits and subscription grants: lock the user before any
	// membership rows so all account-policy mutations use one lock order.
	if _, err := getUserGroupByIdTx(tx, sub.UserId); err != nil {
		return "", false, err
	}
	var membershipProbe UserGroupMembership
	if err := tx.Where("user_id = ?", sub.UserId).Limit(1).Find(&membershipProbe).Error; err != nil {
		if policyTableMissing(err) {
			target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return target, false, legacyErr
		}
		return "", false, err
	}

	policyChanged := false
	applyDowngrade := upgradeGroup == ""
	if upgradeGroup != "" {
		var activeGrantCount int64
		err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group = ?",
				sub.UserId, "active", now, sub.Id, upgradeGroup).
			Count(&activeGrantCount).Error
		if policyTableMissing(err) {
			target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return target, false, legacyErr
		}
		if err != nil {
			return "", false, err
		}
		if activeGrantCount == 0 {
			applyDowngrade = true
			var membership UserGroupMembership
			err := lockForUpdate(tx).
				Where("user_id = ? AND group_name = ?", sub.UserId, upgradeGroup).
				First(&membership).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				if policyTableMissing(err) {
					target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
					return target, false, legacyErr
				}
				return "", false, err
			}
			if err == nil && membership.Manual != nil && !*membership.Manual {
				if err := tx.Delete(&membership).Error; err != nil {
					return "", false, err
				}
				policyChanged = true
			}
		}
	}
	if downgradeGroup != "" && applyDowngrade {
		changed, err := applySubscriptionDowngradeMembershipTx(tx, sub.UserId, downgradeGroup)
		if err != nil {
			return "", false, err
		}
		policyChanged = policyChanged || changed
	}

	// Expiration releases only the membership held by this subscription. Manual
	// memberships remain untouched. An explicit DowngradeGroup becomes the new
	// primary membership; otherwise membership order naturally preserves the
	// pre-subscription primary group. PrevUserGroup remains the fallback for old
	// databases without policy tables (handled above).
	target, primaryChanged, err := syncUserPrimaryGroupWithTx(tx, sub.UserId)
	if err != nil {
		if policyTableMissing(err) {
			legacyTarget, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return legacyTarget, false, legacyErr
		}
		return "", false, err
	}
	_, topupChanged, err := syncUserTopupGroupWithTx(tx, sub.UserId)
	if err != nil {
		if policyTableMissing(err) {
			legacyTarget, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return legacyTarget, false, legacyErr
		}
		return "", false, err
	}
	policyChanged = policyChanged || primaryChanged || topupChanged
	if policyChanged {
		if _, err := IncrementUserPolicyVersionWithTx(tx, sub.UserId); err != nil {
			return "", false, err
		}
	}
	if !primaryChanged {
		// The membership may have changed while the primary group stayed the
		// same. Callers use a non-empty target only for user-facing primary-group
		// messages and cache-group refreshes, so do not report a false transition.
		target = ""
	}
	return target, policyChanged, nil
}

func CreateUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string) (*UserSubscription, error) {
	if tx == nil {
		return nil, errors.New("tx is nil")
	}
	if plan == nil || plan.Id == 0 {
		return nil, errors.New("invalid plan")
	}
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	source = strings.TrimSpace(source)
	if source == "" {
		source = "order"
	}
	if err := lockGroupNamesWithTx(tx, []string{plan.UpgradeGroup, plan.DowngradeGroup}); err != nil {
		return nil, err
	}
	if plan.MaxPurchasePerUser > 0 && source != "admin" && source != "redemption" {
		var count int64
		if err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND plan_id = ?", userId, plan.Id).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			return nil, i18n.NewError(i18n.MsgSubscriptionPurchaseMax, nil)
		}
	}
	nowUnix := getDBTimestamp(tx)
	now := time.Unix(nowUnix, 0)
	endUnix, err := calcPlanEndTime(now, plan)
	if err != nil {
		return nil, err
	}
	resetBase := now
	nextReset := calcNextResetTime(resetBase, plan, endUnix)
	lastReset := int64(0)
	if nextReset > 0 {
		lastReset = now.Unix()
	}
	upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
	prevGroup := ""
	policyChanged := false
	policyTablesAvailable := false
	if upgradeGroup != "" {
		currentGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return nil, err
		}
		if currentGroup != upgradeGroup {
			prevGroup = currentGroup
		}
		var membershipChanged bool
		membershipChanged, policyTablesAvailable, err = addSubscriptionGroupMembershipTx(tx, userId, upgradeGroup)
		if err != nil {
			return nil, err
		}
		if !policyTablesAvailable {
			// Keep old installations and isolated legacy databases working until
			// the policy tables are migrated. This is the pre-multi-group
			// behavior and intentionally does not touch policy/auth versions.
			if currentGroup != upgradeGroup {
				if err := tx.Model(&User{}).Where("id = ?", userId).Update("group", upgradeGroup).Error; err != nil {
					return nil, err
				}
			}
		} else {
			policyChanged = membershipChanged
		}
	}
	allowWalletOverflow := true
	if plan.AllowWalletOverflow != nil {
		allowWalletOverflow = *plan.AllowWalletOverflow
	}
	sub := &UserSubscription{
		UserId:              userId,
		PlanId:              plan.Id,
		AmountTotal:         plan.TotalAmount,
		AmountUsed:          0,
		StartTime:           now.Unix(),
		EndTime:             endUnix,
		Status:              "active",
		Source:              source,
		LastResetTime:       lastReset,
		NextResetTime:       nextReset,
		UpgradeGroup:        upgradeGroup,
		PrevUserGroup:       prevGroup,
		DowngradeGroup:      strings.TrimSpace(plan.DowngradeGroup),
		AllowWalletOverflow: allowWalletOverflow,
		Window5hAmount:      max(plan.Quota5hAmount, 0),
		WeeklyAmount:        max(plan.QuotaWeeklyAmount, 0),
		CreatedAt:           common.GetTimestamp(),
		UpdatedAt:           common.GetTimestamp(),
	}
	if err := tx.Create(sub).Error; err != nil {
		return nil, err
	}
	if policyTablesAvailable {
		_, primaryChanged, err := syncUserPrimaryGroupWithTx(tx, userId)
		if err != nil {
			return nil, err
		}
		policyChanged = policyChanged || primaryChanged
	}
	if policyChanged {
		if _, err := IncrementUserPolicyVersionWithTx(tx, userId); err != nil {
			return nil, err
		}
	}
	sub.PolicyChanged = policyChanged
	return sub, nil
}

func refreshSubscriptionUserGroupCache(userId int, operation string) {
	if err := PublishUserPolicyCache(userId); err != nil {
		common.SysError(fmt.Sprintf("failed to refresh user group cache after %s for user %d: %v", operation, userId, err))
	}
}

// Complete a subscription order (idempotent). Creates a UserSubscription snapshot from the plan.
// expectedPaymentProvider guards against cross-gateway callback attacks (empty skips the check).
// actualPaymentMethod updates the order's PaymentMethod to reflect the real payment type used (empty skips update).
func CompleteSubscriptionOrder(tradeNo string, providerPayload string, expectedPaymentProvider string, actualPaymentMethod string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	var logUserId int
	var logPlanTitle string
	var logMoney float64
	var logPaymentMethod string
	policyChanged := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == common.TopUpStatusSuccess {
			return nil
		}
		if order.Status != common.TopUpStatusPending {
			return ErrSubscriptionOrderStatusInvalid
		}
		plan, err := GetSubscriptionPlanById(order.PlanId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			// still allow completion for already purchased orders
		}
		// 锁定用户行：并发完成同一用户的不同订单（包括多实例部署下）时，
		// 使 CreateUserSubscriptionFromPlanTx 的 MaxPurchasePerUser 检查按用户串行。
		if err := lockGroupNamesWithTx(tx, []string{plan.UpgradeGroup, plan.DowngradeGroup}); err != nil {
			return err
		}
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", order.UserId).First(&userRow).Error; err != nil {
			return err
		}
		subscription, err := CreateUserSubscriptionFromPlanTx(tx, order.UserId, plan, "order")
		if err != nil {
			return err
		}
		policyChanged = subscription.PolicyChanged
		if err := upsertSubscriptionTopUpTx(tx, &order); err != nil {
			return err
		}
		order.Status = common.TopUpStatusSuccess
		order.CompleteTime = common.GetTimestamp()
		if providerPayload != "" {
			order.ProviderPayload = providerPayload
		}
		if actualPaymentMethod != "" && order.PaymentMethod != actualPaymentMethod {
			order.PaymentMethod = actualPaymentMethod
		}
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		logUserId = order.UserId
		logPlanTitle = plan.Title
		logMoney = order.Money
		logPaymentMethod = order.PaymentMethod
		return nil
	})
	if err != nil {
		return err
	}
	if policyChanged && logUserId > 0 {
		refreshSubscriptionUserGroupCache(logUserId, "subscription payment completion")
	}
	if logUserId > 0 {
		RecordLog(logUserId, LogTypeTopup, common.NewMessage("Subscription purchased, plan: {{plan}}, payment amount: {{amount}}, payment method: {{method}}", map[string]any{
			"plan":   logPlanTitle,
			"amount": fmt.Sprintf("%.2f", logMoney),
			"method": logPaymentMethod,
		}))
	}
	return nil
}

func upsertSubscriptionTopUpTx(tx *gorm.DB, order *SubscriptionOrder) error {
	if tx == nil || order == nil {
		return errors.New("invalid subscription order")
	}
	now := common.GetTimestamp()
	var topup TopUp
	if err := tx.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			topup = TopUp{
				UserId:        order.UserId,
				Amount:        0,
				Money:         order.Money,
				TradeNo:       order.TradeNo,
				PaymentMethod: order.PaymentMethod,
				CreateTime:    order.CreateTime,
				CompleteTime:  now,
				Status:        common.TopUpStatusSuccess,
			}
			return tx.Create(&topup).Error
		}
		return err
	}
	topup.Money = order.Money
	if topup.PaymentMethod == "" {
		topup.PaymentMethod = order.PaymentMethod
	} else if topup.PaymentMethod != order.PaymentMethod {
		return ErrPaymentMethodMismatch
	}
	if topup.CreateTime == 0 {
		topup.CreateTime = order.CreateTime
	}
	topup.CompleteTime = now
	topup.Status = common.TopUpStatusSuccess
	return tx.Save(&topup).Error
}

func ExpireSubscriptionOrder(tradeNo string, expectedPaymentProvider string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status != common.TopUpStatusPending {
			return nil
		}
		order.Status = common.TopUpStatusExpired
		order.CompleteTime = common.GetTimestamp()
		return tx.Save(&order).Error
	})
}

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (*common.Message, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return nil, err
	}
	if !plan.Enabled {
		return nil, i18n.NewError(i18n.MsgSubscriptionPlanDisabled, nil)
	}
	sourceNote = strings.TrimSpace(sourceNote)
	if utf8.RuneCountInString(sourceNote) > 255 {
		return nil, errors.New("source_note is too long")
	}
	groupChanged := false
	policyChanged := false
	var groupMessage *common.Message
	err = DB.Transaction(func(tx *gorm.DB) error {
		// Match normal subscription purchases: serialize the user row before
		// checking purchase limits or changing memberships.
		if err := lockGroupNamesWithTx(tx, []string{plan.UpgradeGroup, plan.DowngradeGroup}); err != nil {
			return err
		}
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&userRow).Error; err != nil {
			return err
		}
		beforeGroups, err := getUserGroupsWithTx(tx, userId)
		if err != nil {
			return err
		}
		subscription, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin")
		if err != nil {
			return err
		}
		if sourceNote != "" {
			if err := tx.Model(&UserSubscription{}).Where("id = ?", subscription.Id).
				Update("source_note", sourceNote).Error; err != nil {
				return err
			}
		}
		policyChanged = subscription.PolicyChanged
		afterGroups, err := getUserGroupsWithTx(tx, userId)
		if err != nil {
			return err
		}
		if slices.Equal(beforeGroups, afterGroups) {
			return nil
		}
		groupChanged = true
		beforePrimary, afterPrimary := "", ""
		if len(beforeGroups) > 0 {
			beforePrimary = beforeGroups[0]
		}
		if len(afterGroups) > 0 {
			afterPrimary = afterGroups[0]
		}
		if afterPrimary != beforePrimary && afterPrimary != "" {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": afterPrimary})
			return nil
		}
		upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
		if upgradeGroup != "" && !slices.Contains(beforeGroups, upgradeGroup) && slices.Contains(afterGroups, upgradeGroup) {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": upgradeGroup})
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if groupChanged || policyChanged {
		refreshSubscriptionUserGroupCache(userId, "admin subscription creation")
	}
	return groupMessage, nil
}

func calcSubscriptionBalanceQuota(priceAmount float64) (int, error) {
	if math.IsNaN(priceAmount) || math.IsInf(priceAmount, 0) {
		return 0, errors.New("套餐价格无效")
	}
	if priceAmount <= 0 {
		return 0, nil
	}
	quotaPerUnit := common.GetQuotaPerUnit()
	if quotaPerUnit <= 0 || math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) {
		return 0, errors.New("额度单位配置错误")
	}
	quotaDecimal := decimal.NewFromFloat(priceAmount).
		Mul(decimal.NewFromFloat(quotaPerUnit)).
		Ceil()
	return common.WalletQuotaFromDecimalStrict(quotaDecimal)
}

// PurchaseSubscriptionWithBalance creates a subscription by deducting the user's wallet quota.
func PurchaseSubscriptionWithBalance(userId int, planId int) error {
	if userId <= 0 || planId <= 0 {
		return errors.New("invalid userId or planId")
	}

	var logPlanTitle string
	var logMoney float64
	var chargedQuota int
	policyChanged := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		if err := ValidateSubscriptionPlanPurchase(plan); err != nil {
			return err
		}
		if plan.PriceAmount < 0 {
			return i18n.NewError(i18n.MsgSubscriptionPriceNegative, nil)
		}
		if plan.AllowBalancePay != nil && !*plan.AllowBalancePay {
			return i18n.NewError(i18n.MsgSubscriptionBalancePayNotAllowed, nil)
		}

		requiredQuota, err := calcSubscriptionBalanceQuota(plan.PriceAmount)
		if err != nil {
			return err
		}

		if err := lockGroupNamesWithTx(tx, []string{plan.UpgradeGroup, plan.DowngradeGroup}); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if requiredQuota > 0 && user.Quota < requiredQuota {
			return i18n.NewError(i18n.MsgSubscriptionBalanceInsufficient, nil)
		}
		if requiredQuota > 0 {
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("quota", gorm.Expr("quota - ?", requiredQuota)).Error; err != nil {
				return err
			}
		}

		subscription, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, PaymentMethodBalance)
		if err != nil {
			return err
		}

		now := common.GetTimestamp()
		tradeNo := fmt.Sprintf("SUBBALUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().UnixNano())
		order := &SubscriptionOrder{
			UserId:          userId,
			PlanId:          plan.Id,
			Money:           plan.PriceAmount,
			TradeNo:         tradeNo,
			PaymentMethod:   PaymentMethodBalance,
			PaymentProvider: PaymentProviderBalance,
			Status:          common.TopUpStatusSuccess,
			CreateTime:      now,
			CompleteTime:    now,
			ProviderPayload: fmt.Sprintf("charged_quota=%d", requiredQuota),
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}

		logPlanTitle = plan.Title
		logMoney = plan.PriceAmount
		chargedQuota = requiredQuota
		policyChanged = subscription.PolicyChanged
		return nil
	})
	if err != nil {
		return err
	}

	if chargedQuota > 0 {
		if err := cacheDecrUserQuota(userId, int64(chargedQuota)); err != nil {
			common.SysLog(common.LogText("failed to decrease user quota cache after subscription balance purchase: %s", err.Error()))
		}
	}
	if policyChanged {
		refreshSubscriptionUserGroupCache(userId, "subscription balance purchase")
	}
	RecordLog(userId, LogTypeTopup, common.NewMessage("Subscription purchased with balance, plan: {{plan}}, payment amount: {{amount}}, quota deducted: {{quota}}", map[string]any{
		"plan":   logPlanTitle,
		"amount": fmt.Sprintf("%.2f", logMoney),
		"quota":  chargedQuota,
	}))
	return nil
}

// GetAllActiveUserSubscriptions returns all active subscriptions for a user.
func GetAllActiveUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

// HasActiveSubscriptionGrantingGroup reports whether the user holds an active
// subscription that granted the given group. A request routed through such a
// group must be funded by that subscription alone: wallet balance can never pay
// for it, even after the subscription quota is exhausted.
func HasActiveSubscriptionGrantingGroup(userId int, group string) (bool, error) {
	granted, _, err := GetActiveSubscriptionGroupGrant(userId, group)
	return granted, err
}

// GetActiveSubscriptionGroupGrant reports whether an active subscription grants
// the group and, if so, whether wallet balance may take over once every granting
// subscription's quota is exhausted. A single granting subscription that forbids
// wallet overflow blocks the fallback for the whole group.
func GetActiveSubscriptionGroupGrant(userId int, group string) (granted bool, allowWalletOverflow bool, err error) {
	group = strings.TrimSpace(group)
	if userId <= 0 || group == "" {
		return false, false, nil
	}
	now := common.GetTimestamp()
	var overflowFlags []bool
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group = ?",
			userId, "active", now, group).
		Pluck("allow_wallet_overflow", &overflowFlags).Error; err != nil {
		return false, false, err
	}
	if len(overflowFlags) == 0 {
		return false, false, nil
	}
	return true, !slices.Contains(overflowFlags, false), nil
}

// EnsureNoActiveSubscriptionsForGroups rejects removing the given groups while an
// active subscription still grants them. Group configuration lives in settings
// rather than a table, so without this guard an administrator could delete a group
// that a live subscription is funding, leaving the user with a granted group that no
// longer routes. Cancelling the subscription first releases the group.
func EnsureNoActiveSubscriptionsForGroups(groups []string) error {
	return ensureNoActiveSubscriptionsForGroupsWithTx(DB, groups)
}

func ensureNoActiveSubscriptionsForGroupsWithTx(tx *gorm.DB, groups []string) error {
	if len(groups) == 0 {
		return nil
	}
	normalized := normalizePolicyValues(groups)
	if len(normalized) == 0 {
		return nil
	}
	if !tx.Migrator().HasTable(&UserSubscription{}) {
		return nil
	}
	now := getDBTimestamp(tx)
	var used []string
	err := tx.Model(&UserSubscription{}).
		Distinct("upgrade_group").
		Where("status = ? AND end_time > ? AND upgrade_group IN ?", "active", now, normalized).
		Pluck("upgrade_group", &used).Error
	if err != nil {
		if policyTableMissing(err) {
			return nil
		}
		return err
	}
	if len(used) == 0 {
		return nil
	}
	slices.Sort(used)
	return fmt.Errorf("分组 %s 仍被活跃订阅使用，无法删除；请先取消相关订阅", strings.Join(used, ", "))
}

// HasActiveSubscriptionForGroup reports whether the user holds an active subscription
// that may fund a request in the given group: either it grants that group, or it is a
// generic subscription without a target group (legacy quota packs that never changed a
// user's group). Group-tied subscriptions may only fund the group they granted, which
// keeps subscription quota from being drained by traffic in other groups.
func HasActiveSubscriptionForGroup(userId int, group string) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	query := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now)
	if group = strings.TrimSpace(group); group != "" {
		query = query.Where("upgrade_group = ? OR upgrade_group = ''", group)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// UserActiveSubscriptionsAllowWalletOverflow returns whether wallet balance may be used
// after the user's subscription quota is exhausted. A single active subscription that
// disallows wallet overflow (allow_wallet_overflow = false) blocks the fallback.
func UserActiveSubscriptionsAllowWalletOverflow(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var strictCount int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND allow_wallet_overflow = ?",
			userId, "active", now, false).
		Count(&strictCount).Error; err != nil {
		return false, err
	}
	return strictCount == 0, nil
}

// GetAllUserSubscriptions returns all subscriptions (active and expired) for a user.
func GetAllUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	var subs []UserSubscription
	err := DB.Where("user_id = ?", userId).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

func GetUserSubscriptionUserId(userSubscriptionId int) (int, error) {
	if userSubscriptionId <= 0 {
		return 0, errors.New("invalid userSubscriptionId")
	}
	var subscription UserSubscription
	if err := DB.Select("user_id").Where("id = ?", userSubscriptionId).First(&subscription).Error; err != nil {
		return 0, err
	}
	return subscription.UserId, nil
}

func buildSubscriptionSummaries(subs []UserSubscription) []SubscriptionSummary {
	if len(subs) == 0 {
		return []SubscriptionSummary{}
	}
	result := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		subCopy := sub
		result = append(result, SubscriptionSummary{
			Subscription: &subCopy,
		})
	}
	return result
}

type subscriptionGroupMutationSnapshot struct {
	UserId         int
	Status         string
	UpgradeGroup   string
	DowngradeGroup string
	PrevUserGroup  string
}

func withLockedSubscriptionGroupMutation(userSubscriptionId int, update func(tx *gorm.DB, sub *UserSubscription) error) error {
	const maxRetries = 3
	for attempt := range maxRetries {
		var snapshot subscriptionGroupMutationSnapshot
		if err := DB.Model(&UserSubscription{}).
			Select("user_id", "status", "upgrade_group", "downgrade_group", "prev_user_group").
			Where("id = ?", userSubscriptionId).
			Take(&snapshot).Error; err != nil {
			return err
		}

		retrySnapshot := false
		err := DB.Transaction(func(tx *gorm.DB) error {
			groupNames := []string{snapshot.UpgradeGroup, snapshot.DowngradeGroup, snapshot.PrevUserGroup}
			missingGroups, err := lockGroupNamesIfPresentWithTx(tx, groupNames)
			if err != nil {
				return err
			}
			if missingGroups && (snapshot.Status == SubscriptionStatusActive || snapshot.Status == SubscriptionStatusPaused) {
				retrySnapshot = true
				return ErrGroupNotFound
			}
			var user User
			if err := lockForUpdate(tx).Select("id").Where("id = ?", snapshot.UserId).First(&user).Error; err != nil {
				return err
			}
			var sub UserSubscription
			if err := lockForUpdate(tx).Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			if sub.UserId != snapshot.UserId || sub.Status != snapshot.Status || sub.UpgradeGroup != snapshot.UpgradeGroup ||
				sub.DowngradeGroup != snapshot.DowngradeGroup || sub.PrevUserGroup != snapshot.PrevUserGroup {
				retrySnapshot = true
				return nil
			}
			return update(tx, &sub)
		})
		if errors.Is(err, ErrGroupNotFound) && retrySnapshot {
			continue
		}
		if err != nil {
			return err
		}
		if !retrySnapshot {
			return nil
		}
		if attempt == maxRetries-1 {
			return ErrGroupNotFound
		}
	}
	return ErrGroupNotFound
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     "cancelled",
			"end_time":   now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription update")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}

// AdminPauseUserSubscription suspends an active subscription: it stops funding
// requests and releases the group it granted, but keeps its quota and can be
// resumed later. The remaining validity is preserved across the pause.
func AdminPauseUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := GetDBTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if sub.Status != SubscriptionStatusActive || sub.EndTime <= now {
			return ErrSubscriptionNotActive
		}
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     SubscriptionStatusPaused,
			"paused_at":  now,
			"updated_at": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription pause")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}

// AdminResumeUserSubscription reactivates a paused subscription, extends its
// end time by the paused duration and re-grants its group.
func AdminResumeUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := GetDBTimestamp()
	policyChanged := false
	var groupMessage *common.Message
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if sub.Status != SubscriptionStatusPaused {
			return ErrSubscriptionNotPaused
		}
		pausedFor := int64(0)
		if sub.PausedAt > 0 && now > sub.PausedAt {
			pausedFor = now - sub.PausedAt
		}
		endTime := sub.EndTime
		if endTime > 0 && endTime <= math.MaxInt64-pausedFor {
			endTime += pausedFor
		}
		if endTime <= now {
			return i18n.NewError(i18n.MsgSubscriptionExpiredCannotResume, nil)
		}
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     SubscriptionStatusActive,
			"paused_at":  0,
			"end_time":   endTime,
			"updated_at": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}
		upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
		if upgradeGroup == "" {
			return nil
		}
		membershipChanged, policyTablesAvailable, err := addSubscriptionGroupMembershipTx(tx, sub.UserId, upgradeGroup)
		if err != nil {
			return err
		}
		if !policyTablesAvailable {
			return tx.Model(&User{}).Where("id = ?", sub.UserId).Update("group", upgradeGroup).Error
		}
		target, primaryChanged, err := syncUserPrimaryGroupWithTx(tx, sub.UserId)
		if err != nil {
			return err
		}
		policyChanged = membershipChanged || primaryChanged
		if policyChanged {
			if _, err := IncrementUserPolicyVersionWithTx(tx, sub.UserId); err != nil {
				return err
			}
		}
		if primaryChanged && target != "" {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": target})
		} else if membershipChanged {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": upgradeGroup})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if policyChanged && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription resume")
	}
	return groupMessage, nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription deletion")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}

// AdminRevokeUserPlanSubscriptions invalidates every active subscription a user
// holds for the plan, so an administrator can revoke one plan across users
// without targeting individual subscription ids. Cancelling (rather than
// deleting) keeps the billing history intact.
func AdminRevokeUserPlanSubscriptions(userId int, planId int) (int, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?",
		userId, planId, "active", now).Order("id asc").Find(&subs).Error; err != nil {
		return 0, err
	}
	cancelled := 0
	for i := range subs {
		if _, err := AdminInvalidateUserSubscription(subs[i].Id); err != nil {
			return cancelled, err
		}
		cancelled++
	}
	return cancelled, nil
}

// AdminDeleteUserPlanSubscriptions hard-deletes every active subscription a user
// holds for the plan. Unlike cancelling, this removes the records entirely, so it
// is reserved for mistaken or test assignments. Historical expired rows are left
// untouched.
func AdminDeleteUserPlanSubscriptions(userId int, planId int) (int, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?",
		userId, planId, "active", now).Order("id asc").Find(&subs).Error; err != nil {
		return 0, err
	}
	deleted := 0
	for i := range subs {
		if _, err := AdminDeleteUserSubscription(subs[i].Id); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

func resetUserSubscriptionTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64, advanceResetTime bool) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	sub.AmountUsed = 0
	sub.Window5hUsed, sub.Window5hEndTime = 0, 0
	sub.WeeklyUsed, sub.WeeklyEndTime = 0, 0
	if advanceResetTime {
		nextReset := calcNextResetTime(time.Unix(now, 0), plan, sub.EndTime)
		sub.NextResetTime = nextReset
		if nextReset > 0 {
			sub.LastResetTime = now
		} else {
			sub.LastResetTime = 0
		}
	}
	return tx.Save(sub).Error
}

func buildSubscriptionResetResult(plan *SubscriptionPlan, subs []UserSubscription, advanceResetTime bool) *SubscriptionResetResult {
	userIds := make([]int, 0, len(subs))
	seenUsers := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if _, ok := seenUsers[sub.UserId]; ok {
			continue
		}
		seenUsers[sub.UserId] = struct{}{}
		userIds = append(userIds, sub.UserId)
	}
	return &SubscriptionResetResult{
		PlanId:           plan.Id,
		MatchedCount:     len(subs),
		ResetCount:       len(subs),
		UserCount:        len(userIds),
		AdvanceResetTime: advanceResetTime,
		PlanTitle:        plan.Title,
		AffectedUserIds:  userIds,
	}
}

func adminResetUserSubscriptionsByPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?", userId, plan.Id, "active", now).
		Order("end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, common.NewMessage("This user has no active subscription to this plan")
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func adminResetPlanSubscriptionsTx(tx *gorm.DB, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("plan_id = ? AND status = ? AND end_time > ?", plan.Id, "active", now).
		Order("user_id asc, end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func AdminResetUserSubscriptionsByPlan(userId int, planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetUserSubscriptionsByPlanTx(tx, userId, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func AdminResetPlanSubscriptions(planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if planId <= 0 {
		return nil, errors.New("invalid planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetPlanSubscriptionsTx(tx, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	subscriptionIDsByUser := make(map[int][]int, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			subscriptionIDsByUser[sub.UserId] = append(subscriptionIDsByUser[sub.UserId], sub.Id)
		}
	}
	userIDs := make([]int, 0, len(subscriptionIDsByUser))
	for userId := range subscriptionIDsByUser {
		userIDs = append(userIDs, userId)
	}
	slices.Sort(userIDs)
	for _, userId := range userIDs {
		selectedSubscriptionIDs := subscriptionIDsByUser[userId]
		cacheGroup := ""
		policyChanged := false
		userExpiredCount := 0
		var err error
		for attempt := range 3 {
			retryGroupSnapshot := false
			err = DB.Transaction(func(tx *gorm.DB) error {
				var candidates []UserSubscription
				if err := tx.
					Where("user_id = ? AND id IN ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, selectedSubscriptionIDs, "active", now).
					Order("end_time asc, id asc").Find(&candidates).Error; err != nil {
					return err
				}
				candidateByID := make(map[int]UserSubscription, len(candidates))
				groupNames := make([]string, 0, len(candidates)*3)
				for _, candidate := range candidates {
					candidateByID[candidate.Id] = candidate
					groupNames = append(groupNames, candidate.UpgradeGroup, candidate.DowngradeGroup, candidate.PrevUserGroup)
				}
				if _, err := lockGroupNamesIfPresentWithTx(tx, groupNames); err != nil {
					return err
				}
				var user User
				if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&user).Error; err != nil {
					return err
				}
				var due []UserSubscription
				if err := lockForUpdate(tx).
					Where("user_id = ? AND id IN ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, selectedSubscriptionIDs, "active", now).
					Order("end_time asc, id asc").Find(&due).Error; err != nil {
					return err
				}
				for _, sub := range due {
					snapshot, exists := candidateByID[sub.Id]
					if !exists || sub.UpgradeGroup != snapshot.UpgradeGroup || sub.DowngradeGroup != snapshot.DowngradeGroup || sub.PrevUserGroup != snapshot.PrevUserGroup {
						retryGroupSnapshot = true
						return nil
					}
				}
				userExpiredCount = 0
				for i := range due {
					sub := &due[i]
					sub.Status = "expired"
					sub.UpdatedAt = common.GetTimestamp()
					if err := tx.Save(sub).Error; err != nil {
						return err
					}
					userExpiredCount++
					target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
					if err != nil {
						return err
					}
					policyChanged = policyChanged || changed
					if target != "" {
						cacheGroup = target
					}
				}
				return nil
			})
			if retryGroupSnapshot && attempt < 2 {
				continue
			}
			if retryGroupSnapshot && err == nil {
				err = ErrGroupNotFound
			}
			if err != nil || !retryGroupSnapshot || attempt == 2 {
				break
			}
		}
		if err != nil {
			return expiredCount, err
		}
		expiredCount += userExpiredCount
		if cacheGroup != "" || policyChanged {
			refreshSubscriptionUserGroupCache(userId, "subscription expiration")
		}
	}
	return expiredCount, nil
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	Status             string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt          int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt          int64  `json:"updated_at" gorm:"bigint;index"`
}

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			return tx.Save(sub).Error
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	return tx.Save(sub).Error
}

// rollUsageWindows opens a fresh window for every limited rolling window whose
// previous window has closed (or never opened). Unlimited windows are ignored.
func (s *UserSubscription) rollUsageWindows(now int64) {
	if s.Window5hAmount > 0 && s.Window5hEndTime <= now {
		s.Window5hUsed, s.Window5hEndTime = 0, now+SubscriptionWindow5hSeconds
	}
	if s.WeeklyAmount > 0 && s.WeeklyEndTime <= now {
		s.WeeklyUsed, s.WeeklyEndTime = 0, now+SubscriptionWindowWeeklySeconds
	}
}

// exhaustedUsageWindow returns a user-facing reason when a rolling window
// cannot absorb amount, or "" when every window still has room. Callers must
// roll the windows first so a closed window is not reported as exhausted.
func (s *UserSubscription) exhaustedUsageWindow(amount int64) string {
	format := func(label string, end int64) string {
		return fmt.Sprintf("%s额度已用完，将于 %s 重置", label, time.Unix(end, 0).Format("2006-01-02 15:04:05"))
	}
	if s.Window5hAmount > 0 && s.Window5hAmount-s.Window5hUsed < amount {
		return format("5 小时", s.Window5hEndTime)
	}
	if s.WeeklyAmount > 0 && s.WeeklyAmount-s.WeeklyUsed < amount {
		return format("每周", s.WeeklyEndTime)
	}
	return ""
}

// addUsageWindowDelta applies a consume (positive) or refund (negative) delta
// to every limited window. Window counters saturate instead of failing so a
// settlement can never be rejected by a secondary limit.
func (s *UserSubscription) addUsageWindowDelta(delta int64) {
	apply := func(used int64) int64 {
		if delta > 0 && used > math.MaxInt64-delta {
			return math.MaxInt64
		}
		return max(used+delta, 0)
	}
	if s.Window5hAmount > 0 {
		s.Window5hUsed = apply(s.Window5hUsed)
	}
	if s.WeeklyAmount > 0 {
		s.WeeklyUsed = apply(s.WeeklyUsed)
	}
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
// When group is non-empty, only subscriptions that granted that group may fund the
// request, so a request in a subscription-owned group never draws on an unrelated
// subscription.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64, group string) (*SubscriptionPreConsumeResult, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return nil, errors.New("requestId is empty")
	}
	if amount <= 0 {
		return nil, errors.New("amount must be > 0")
	}
	now := GetDBTimestamp()

	returnValue := &SubscriptionPreConsumeResult{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing SubscriptionPreConsumeRecord
		query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
		if query.Error != nil {
			return query.Error
		}
		if query.RowsAffected > 0 {
			if existing.Status == "refunded" {
				return errors.New("subscription pre-consume already refunded")
			}
			var sub UserSubscription
			if err := tx.Where("id = ?", existing.UserSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = existing.PreConsumed
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = sub.AmountUsed
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}

		var subs []UserSubscription
		if err := lockForUpdate(tx).
			Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
			Order("end_time asc, id asc").
			Find(&subs).Error; err != nil {
			return errors.New("no active subscription")
		}
		if len(subs) == 0 {
			return errors.New("no active subscription")
		}
		blockedReason := ""
		for _, candidate := range subs {
			sub := candidate
			subGroup := strings.TrimSpace(sub.UpgradeGroup)
			// 非通用订阅（upgrade_group 非空）只能为其授予的分组付费；无分组的通用
			// 订阅仍可为任意分组付费，保持历史行为。
			if group != "" && subGroup != group && subGroup != "" {
				continue
			}
			plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
			if err != nil {
				return err
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
				return err
			}
			usedBefore := sub.AmountUsed
			if sub.AmountTotal > 0 && sub.AmountTotal-usedBefore < amount {
				blockedReason = "总额度不足"
				continue
			}
			sub.rollUsageWindows(now)
			if reason := sub.exhaustedUsageWindow(amount); reason != "" {
				blockedReason = reason
				continue
			}
			record := &SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: sub.Id,
				PreConsumed:        amount,
				Status:             "consumed",
			}
			if err := tx.Create(record).Error; err != nil {
				var dup SubscriptionPreConsumeRecord
				if err2 := tx.Where("request_id = ?", requestId).First(&dup).Error; err2 == nil {
					if dup.Status == "refunded" {
						return errors.New("subscription pre-consume already refunded")
					}
					returnValue.UserSubscriptionId = sub.Id
					returnValue.PreConsumed = dup.PreConsumed
					returnValue.AmountTotal = sub.AmountTotal
					returnValue.AmountUsedBefore = sub.AmountUsed
					returnValue.AmountUsedAfter = sub.AmountUsed
					return nil
				}
				return err
			}
			if amount > math.MaxInt64-sub.AmountUsed {
				return errors.New("subscription used amount overflow")
			}
			sub.AmountUsed += amount
			sub.addUsageWindowDelta(amount)
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = amount
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = usedBefore
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}
		if blockedReason != "" {
			return fmt.Errorf("subscription quota insufficient, need=%d: %s", amount, blockedReason)
		}
		return fmt.Errorf("subscription quota insufficient, need=%d", amount)
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).
			Where("request_id = ?", requestId).First(&record).Error; err != nil {
			return err
		}
		if record.Status == "refunded" {
			return nil
		}
		if record.PreConsumed <= 0 {
			record.Status = "refunded"
			return tx.Save(&record).Error
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
			return err
		}
		record.Status = "refunded"
		return tx.Save(&record).Error
	})
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil || plan == nil {
			continue
		}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := lockForUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old idempotency records to keep table small.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	res := DB.Where("updated_at < ?", cutoff).Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}

type SubscriptionPlanInfo struct {
	PlanId       int
	PlanTitle    string
	UpgradeGroup string
}

func GetSubscriptionPlanInfoByUserSubscriptionId(userSubscriptionId int) (*SubscriptionPlanInfo, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	cacheKey := fmt.Sprintf("sub:%d", userSubscriptionId)
	if cached, found, err := getSubscriptionPlanInfoCache().Get(cacheKey); err == nil && found {
		return &cached, nil
	}
	var sub UserSubscription
	if err := DB.Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
	if err != nil {
		return nil, err
	}
	info := &SubscriptionPlanInfo{
		PlanId:       sub.PlanId,
		PlanTitle:    plan.Title,
		UpgradeGroup: strings.TrimSpace(sub.UpgradeGroup),
	}
	_ = getSubscriptionPlanInfoCache().SetWithTTL(cacheKey, *info, subscriptionPlanInfoCacheTTL())
	return info, nil
}

// Update subscription used amount by delta (positive consume more, negative refund).
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta)
	})
}

// SettleUserSubscriptionDelta applies a post-request settlement delta and
// returns the amount actually applied to AmountUsed. Unlike
// PostConsumeUserSubscriptionDelta, which refuses overruns during reservation,
// a positive delta that exceeds the remaining allowance fills the subscription
// to AmountTotal and logs the uncovered part so subsequent requests do not keep
// passing small pre-consumes on an unexhausted plan.
func SettleUserSubscriptionDelta(userSubscriptionId int, delta int64) (applied int64, err error) {
	if userSubscriptionId <= 0 {
		return 0, errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return 0, nil
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		charge := delta
		if charge > 0 {
			if sub.AmountUsed < 0 {
				sub.AmountUsed = 0
			}
			if sub.AmountTotal > 0 {
				charge = min(charge, max(sub.AmountTotal-max(sub.AmountUsed, 0), int64(0)))
			} else {
				charge = min(charge, math.MaxInt64-sub.AmountUsed)
			}
		} else if charge < 0 {
			if charge == math.MinInt64 || sub.AmountUsed <= 0 {
				charge = 0
			} else if -charge > sub.AmountUsed {
				charge = -sub.AmountUsed
			}
		}
		newUsed := max(sub.AmountUsed+charge, 0)
		applied = newUsed - sub.AmountUsed
		sub.AmountUsed = newUsed
		sub.addUsageWindowDelta(applied)
		return tx.Save(&sub).Error
	})
	if err != nil {
		return 0, err
	}
	if delta > 0 && applied < delta {
		common.SysLog(common.LogText("subscription %d exhausted at settlement, %d quota of the final delta uncovered", userSubscriptionId, delta-applied))
	}
	return applied, nil
}

func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	if tx == nil || userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	if delta > 0 && sub.AmountUsed > math.MaxInt64-delta {
		return errors.New("subscription used amount overflow")
	}
	if delta < 0 && delta != math.MinInt64 && sub.AmountUsed < -delta {
		sub.AmountUsed = 0
	} else if delta == math.MinInt64 {
		sub.AmountUsed = 0
	} else {
		sub.AmountUsed += delta
		if sub.AmountUsed < 0 {
			sub.AmountUsed = 0
		}
	}
	if sub.AmountTotal > 0 && sub.AmountUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", sub.AmountUsed, sub.AmountTotal)
	}
	sub.addUsageWindowDelta(delta)
	return tx.Save(&sub).Error
}
