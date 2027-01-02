package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
)

func GetTopUpInfo(c *gin.Context) {
	complianceConfirmed := operation_setting.IsPaymentComplianceConfirmed()
	paymentSetting := operation_setting.GetPaymentSetting()

	// 获取支付方式
	payMethods := operation_setting.GetPayMethods()
	if !complianceConfirmed {
		payMethods = []map[string]string{}
	}

	// 如果启用了 Stripe 支付，添加到支付方法列表
	if isStripeTopUpEnabled() {
		// 检查是否已经包含 Stripe
		hasStripe := false
		for _, method := range payMethods {
			if method["type"] == "stripe" {
				hasStripe = true
				break
			}
		}

		if !hasStripe {
			stripeMethod := map[string]string{
				"name":      "Stripe",
				"type":      "stripe",
				"color":     "#635BFF",
				"min_topup": strconv.FormatInt(getTopUpMinimum(setting.StripeMinTopUp), 10),
			}
			payMethods = append(payMethods, stripeMethod)
		}
	}

	// Waffo Pancake is displayed above the standard Waffo gateway.
	enableWaffoPancake := isWaffoPancakeTopUpEnabled()
	if enableWaffoPancake {
		hasWaffoPancake := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffoPancake {
				hasWaffoPancake = true
				break
			}
		}

		if !hasWaffoPancake {
			payMethods = append(payMethods, map[string]string{
				"name":      "Waffo Pancake",
				"type":      model.PaymentMethodWaffoPancake,
				"color":     "#F97316",
				"min_topup": strconv.FormatInt(getTopUpMinimum(setting.WaffoPancakeMinTopUp), 10),
			})
		}
	}

	// 如果启用了 Waffo 支付，添加到支付方法列表
	enableWaffo := isWaffoTopUpEnabled()
	if enableWaffo {
		hasWaffo := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffo {
				hasWaffo = true
				break
			}
		}

		if !hasWaffo {
			waffoMethod := map[string]string{
				"name":      "Waffo (Global Payment)",
				"type":      model.PaymentMethodWaffo,
				"color":     "#3B82F6",
				"min_topup": strconv.FormatInt(getTopUpMinimum(setting.WaffoMinTopUp), 10),
			}
			payMethods = append(payMethods, waffoMethod)
		}
	}

	data := gin.H{
		"enable_online_topup":              isEpayTopUpEnabled(),
		"enable_stripe_topup":              isStripeTopUpEnabled(),
		"enable_creem_topup":               isCreemTopUpEnabled(),
		"enable_waffo_topup":               enableWaffo,
		"enable_waffo_pancake_topup":       enableWaffoPancake,
		"enable_redemption":                complianceConfirmed,
		"payment_compliance_confirmed":     complianceConfirmed,
		"payment_compliance_terms_version": operation_setting.CurrentComplianceTermsVersion,
		"waffo_pay_methods": func() any {
			if enableWaffo {
				return setting.GetWaffoPayMethods()
			}
			return nil
		}(),
		"creem_products":          setting.CreemProducts,
		"pay_methods":             payMethods,
		"min_topup":               getTopUpMinimum(operation_setting.GetMinTopUp()),
		"stripe_min_topup":        getTopUpMinimum(setting.StripeMinTopUp),
		"waffo_min_topup":         getTopUpMinimum(setting.WaffoMinTopUp),
		"waffo_pancake_min_topup": getTopUpMinimum(setting.WaffoPancakeMinTopUp),
		"amount_options":          paymentSetting.AmountOptions,
		"discount":                paymentSetting.AmountDiscount,
		"topup_link":              common.TopUpLink,
	}
	common.ApiSuccess(c, data)
}

type EpayRequest struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

type AmountRequest struct {
	Amount int64 `json:"amount"`
}

type topUpQuote struct {
	PayMoney     float64
	Quota        int
	LegacyAmount int64
}

func GetEpayClient() *epay.Client {
	if operation_setting.PayAddress == "" || operation_setting.EpayId == "" {
		return nil
	}
	config := &epay.Config{
		PartnerID: operation_setting.EpayId,
		Key:       operation_setting.EpayKey,
	}
	if paymentSetting := operation_setting.GetPaymentSetting(); paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		config.SignType = epay.SignTypeRSA
		config.MerchantPrivateKey = paymentSetting.EpayMerchantPrivateKey
		config.PlatformPublicKey = paymentSetting.EpayPlatformPublicKey
	} else if operation_setting.EpayKey == "" {
		return nil
	}
	withUrl, err := epay.NewClient(config, operation_setting.PayAddress)
	if err != nil {
		return nil
	}
	return withUrl
}

const (
	epayRSACreatePath       = "/api/pay/create"
	epayRSARequestTimeout   = 30 * time.Second
	epayRSAMaxResponseBytes = 1 << 20 // 1 MiB
)

var errEpayCreateOutcomeUncertain = errors.New("epay create order outcome uncertain")

func isEpayRSAClient(client *epay.Client) bool {
	return client != nil && client.Config != nil && strings.EqualFold(client.Config.SignType, epay.SignTypeRSA)
}

func epayCallbackPartnerMatches(client *epay.Client, params map[string]string) bool {
	if client == nil || client.Config == nil {
		return false
	}
	if !isEpayRSAClient(client) {
		return true
	}
	expectedPID := client.Config.PartnerID
	if strings.TrimSpace(expectedPID) == "" {
		return false
	}
	return params["pid"] == expectedPID
}

func calculateTopUpPayMoney(amount decimal.Decimal, discountKey int64, displayType string, quotaPerUnit float64) (float64, error) {
	if !amount.IsPositive() {
		return 0, i18n.NewError(i18n.MsgTopupAmountMustBePositive, nil)
	}
	if displayType == operation_setting.QuotaDisplayTypeTokens {
		amount = amount.Div(decimal.NewFromFloat(quotaPerUnit))
	}
	price := operation_setting.GetPrice()
	if price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return 0, i18n.NewError(i18n.MsgTopupPriceConfigInvalid, nil)
	}
	discount := 1.0
	if configured, ok := operation_setting.GetTopUpDiscount(int(discountKey)); ok {
		if math.IsNaN(configured) || math.IsInf(configured, 0) {
			return 0, i18n.NewError(i18n.MsgTopupDiscountConfigInvalid, nil)
		}
		if configured > 0 {
			discount = configured
		}
	}

	payMoney := amount.
		Mul(decimal.NewFromFloat(price)).
		Mul(decimal.NewFromFloat(discount)).
		InexactFloat64()
	if payMoney <= 0 || payMoney > float64(math.MaxInt64)/100 || math.IsNaN(payMoney) || math.IsInf(payMoney, 0) {
		return 0, i18n.NewError(i18n.MsgTopupAmountConfigInvalid, nil)
	}
	return payMoney, nil
}

// startEpayPurchase initiates an Epay checkout.
// In MD5 mode it returns the gateway submit URL and signed form parameters for browser POST.
// In RSA mode it posts the merchant-signed request directly from the server to /api/pay/create
// and returns only the verified jump URL with an empty parameter map so the merchant RSA signature
// never leaves the backend.
func startEpayPurchase(ctx context.Context, client *epay.Client, args *epay.PurchaseArgs, clientIP string) (string, map[string]string, error) {
	if !isEpayRSAClient(client) {
		return client.Purchase(args)
	}
	if args == nil || args.NotifyUrl == nil || args.ReturnUrl == nil || client.BaseUrl == nil {
		return "", nil, errors.New("epay create order missing required arguments")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}
	signedParams, err := client.SignParams(map[string]string{
		"type":         args.Type,
		"out_trade_no": args.ServiceTradeNo,
		"notify_url":   args.NotifyUrl.String(),
		"return_url":   args.ReturnUrl.String(),
		"name":         args.Name,
		"money":        args.Money,
		"device":       string(args.Device),
		"method":       "jump",
		"clientip":     clientIP,
	})
	if err != nil {
		return "", nil, err
	}

	createURL := *client.BaseUrl
	createURL.Path = path.Join(createURL.Path, epayRSACreatePath)
	createURL.RawPath = ""
	createURL.RawQuery = ""
	createURL.Fragment = ""

	form := url.Values{}
	for key, value := range signedParams {
		form.Set(key, value)
	}

	reqCtx, cancel := context.WithTimeout(ctx, epayRSARequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, createURL.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	httpClient := &http.Client{
		Timeout: epayRSARequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errEpayCreateOutcomeUncertain, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("epay create order returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, epayRSAMaxResponseBytes+1))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errEpayCreateOutcomeUncertain, err)
	}
	if len(body) > epayRSAMaxResponseBytes {
		return "", nil, errors.New("epay create order response exceeds maximum size")
	}

	fields, err := client.VerifyResponse(body)
	if err != nil {
		return "", nil, err
	}
	if pid := strings.TrimSpace(fields["pid"]); pid != "" && pid != client.Config.PartnerID {
		return "", nil, errors.New("epay create order partner id mismatch")
	}
	payType := strings.TrimSpace(fields["pay_type"])
	if !strings.EqualFold(payType, "jump") {
		return "", nil, fmt.Errorf("epay create order returned unsupported pay_type %q", payType)
	}
	payInfo := strings.TrimSpace(fields["pay_info"])
	parsedPayURL, err := url.Parse(payInfo)
	if err != nil || (!strings.EqualFold(parsedPayURL.Scheme, "http") && !strings.EqualFold(parsedPayURL.Scheme, "https")) || parsedPayURL.Host == "" {
		return "", nil, errors.New("epay create order returned invalid payment URL")
	}
	return payInfo, map[string]string{}, nil
}

func getUnifiedTopupPayMoney(amount float64) float64 {
	if amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return 0
	}
	payMoney, err := calculateTopUpPayMoney(
		decimal.NewFromFloat(amount),
		int64(amount),
		operation_setting.GetQuotaDisplayType(),
		common.GetQuotaPerUnit(),
	)
	if err != nil {
		return 0
	}
	return payMoney
}

func quoteTopUp(amount int64) (topUpQuote, error) {
	if amount <= 0 {
		return topUpQuote{}, i18n.NewError(i18n.MsgTopupAmountMustBePositive, nil)
	}

	displayType := operation_setting.GetQuotaDisplayType()
	quotaPerUnit := common.GetQuotaPerUnit()
	dAmount := decimal.NewFromInt(amount)
	dBaseAmount := dAmount
	quotaDecimal := dAmount.Mul(decimal.NewFromFloat(quotaPerUnit))
	if displayType == operation_setting.QuotaDisplayTypeTokens {
		dBaseAmount = dAmount.Div(decimal.NewFromFloat(quotaPerUnit))
		quotaDecimal = dAmount
	}

	quota, err := common.WalletQuotaFromDecimalStrict(quotaDecimal)
	if err != nil || quota <= 0 {
		if maxAmount := getMaxTopUpAmount(); maxAmount > 0 && amount > maxAmount {
			return topUpQuote{}, i18n.NewError(i18n.MsgTopupAmountAboveMax, map[string]any{"Max": maxAmount})
		}
		return topUpQuote{}, i18n.NewError(i18n.MsgTopupAmountOutOfRange, nil)
	}
	legacyAmount := dBaseAmount.Truncate(0)
	if legacyAmount.LessThan(decimal.NewFromInt(1)) || legacyAmount.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return topUpQuote{}, i18n.NewError(i18n.MsgTopupAmountOutOfRange, nil)
	}
	payMoney, err := calculateTopUpPayMoney(dAmount, amount, displayType, quotaPerUnit)
	if err != nil {
		return topUpQuote{}, err
	}

	return topUpQuote{
		PayMoney:     payMoney,
		Quota:        quota,
		LegacyAmount: legacyAmount.IntPart(),
	}, nil
}

// getPayMoney keeps the historical helper signature for callers and tests.
// Group-based top-up pricing is retired; the group parameter is ignored.
func getPayMoney(amount int64, _ string) float64 {
	return getUnifiedTopupPayMoney(float64(amount))
}

func getTopUpMinimum(minTopUp int) int64 {
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		quota, err := common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(int64(minTopUp)).Mul(decimal.NewFromFloat(common.GetQuotaPerUnit())),
		)
		if err != nil {
			return int64(common.MaxWalletQuota)
		}
		return int64(quota)
	}
	return int64(minTopUp)
}

func getMinTopup() int64 {
	return getTopUpMinimum(operation_setting.GetMinTopUp())
}

func getTopUpQuota(amount int64) (int, error) {
	quota := decimal.NewFromInt(amount)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		quotaPerUnit := decimal.NewFromFloat(common.GetQuotaPerUnit())
		quota = decimal.NewFromInt(quota.Div(quotaPerUnit).IntPart()).Mul(quotaPerUnit)
	} else {
		quota = quota.Mul(decimal.NewFromFloat(common.GetQuotaPerUnit()))
	}
	return common.WalletQuotaFromDecimalStrict(quota)
}

func getMaxTopUpAmount() int64 {
	quotaPerUnitValue := common.GetQuotaPerUnit()
	if quotaPerUnitValue <= 0 {
		return 0
	}
	quotaPerUnit := decimal.NewFromFloat(quotaPerUnitValue)
	maxStoredAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(quotaPerUnit).
		Floor()
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		return maxStoredAmount.Add(decimal.NewFromInt(1)).
			Mul(quotaPerUnit).
			Ceil().
			Sub(decimal.NewFromInt(1)).
			IntPart()
	}
	return maxStoredAmount.IntPart()
}

func validateCreditedQuota(quota decimal.Decimal) (int, error) {
	value, err := common.WalletQuotaFromDecimalStrict(quota)
	if err != nil {
		return 0, i18n.NewError(i18n.MsgTopupQuotaOutOfRange, nil)
	}
	if value <= 0 {
		return 0, i18n.NewError(i18n.MsgTopupQuotaMustBePositive, nil)
	}
	return value, nil
}

func validateTopUpQuota(amount int64) (int, error) {
	quota, err := getTopUpQuota(amount)
	if err == nil && quota > 0 {
		return quota, nil
	}
	maxAmount := getMaxTopUpAmount()
	if maxAmount > 0 && amount > maxAmount {
		return 0, i18n.NewError(i18n.MsgTopupAmountAboveMax, map[string]any{"Max": maxAmount})
	}
	return 0, i18n.NewError(i18n.MsgTopupInvalidQuota, nil)
}

// paymentError answers payment endpoints in their {"message": "error",
// "data": text} shape. When err is or wraps a *common.Message, the response
// also carries message_key and message_params for the web console.
func paymentError(c *gin.Context, err error) {
	err = common.PublicError(err)
	body := gin.H{"message": "error", "data": err.Error()}
	var message *common.Message
	if errors.As(err, &message) {
		maps.Copy(body, message.Fields())
	}
	c.JSON(http.StatusOK, body)
}

// topUpCapacityError turns a wallet-capacity check failure into a message for
// the caller; unexpected (database) errors stay in the server log.
func topUpCapacityError(err error) error {
	switch {
	case errors.Is(err, model.ErrTopUpQuotaLimitExceeded):
		return i18n.NewError(i18n.MsgTopupQuotaLimitExceeded, nil)
	case errors.Is(err, model.ErrInvalidTopUpQuota):
		return i18n.NewError(i18n.MsgTopupInvalidQuota, nil)
	}
	common.SysError("failed to check top-up quota capacity: " + err.Error())
	return i18n.NewError(i18n.MsgDatabaseError, nil)
}

func rejectInvalidCreditedQuota(c *gin.Context, userId int, quota decimal.Decimal) bool {
	creditedQuota, err := validateCreditedQuota(quota)
	if err == nil {
		if err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota); err != nil {
			err = topUpCapacityError(err)
		}
	}
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.ErrorMessage(c, err)})
		return true
	}
	return false
}

func rejectInvalidTopUpQuota(c *gin.Context, userId int, amount int64) bool {
	creditedQuota, err := validateTopUpQuota(amount)
	if err == nil {
		if err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota); err != nil {
			err = topUpCapacityError(err)
		}
	}
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.ErrorMessage(c, err)})
		return true
	}
	return false
}

func rejectInvalidTopUpQuote(c *gin.Context, userID int, quote topUpQuote) bool {
	if err := model.ValidateTopUpQuotaCapacity(userID, quote.Quota); err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.ErrorMessage(c, topUpCapacityError(err))})
		return true
	}
	return false
}

func RequestEpay(c *gin.Context) {
	if !isPaymentComplianceConfirmed() {
		paymentError(c, common.NewMessage("Payment, redemption, subscription, and invitation reward features are disabled. The administrator must confirm compliance terms before enabling them."))
		return
	}
	var req EpayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgInvalidParams)})
		return
	}
	if !isEpayTopUpEnabled() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgPaymentNotConfigured)})
		return
	}
	id := c.GetInt("id")
	if req.Amount < getMinTopup() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgTopupAmountBelowMin, map[string]any{"Min": getMinTopup()})})
		return
	}
	quote, err := quoteTopUp(req.Amount)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.ErrorMessage(c, err)})
		return
	}
	if rejectInvalidTopUpQuote(c, id, quote) {
		return
	}
	if quote.PayMoney < 0.01 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgTopupAmountTooLow)})
		return
	}

	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgPaymentMethodNotExists)})
		return
	}

	callBackAddress := service.GetCallbackAddress()
	returnUrl, _ := url.Parse(paymentReturnPath("/usage-logs"))
	notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify")
	tradeNo := fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix())
	tradeNo = fmt.Sprintf("USR%dNO%s", id, tradeNo)
	client := GetEpayClient()
	if client == nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgPaymentNotConfigured)})
		return
	}
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          quote.LegacyAmount,
		Quota:           int64(quote.Quota),
		Money:           quote.PayMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err = topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 创建充值订单失败 user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgPaymentCreateFailed)})
		return
	}
	uri, params, err := startEpayPurchase(c.Request.Context(), client, &epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           fmt.Sprintf("TUC%d", req.Amount),
		Money:          strconv.FormatFloat(quote.PayMoney, 'f', 2, 64),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	}, c.ClientIP())
	if err != nil {
		if !errors.Is(err, errEpayCreateOutcomeUncertain) {
			topUp.Status = common.TopUpStatusFailed
			if updateErr := topUp.Update(); updateErr != nil {
				logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 标记失败订单状态失败 trade_no=%s error=%q", tradeNo, updateErr.Error()))
			}
		}
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to start payment user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgPaymentStartFailed)})
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up order created user_id=%d trade_no=%s payment_method=%s amount=%d money=%.2f uri=%q params=%q", id, tradeNo, req.PaymentMethod, req.Amount, quote.PayMoney, uri, common.GetJsonString(params)))
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": params, "url": uri})
}

// tradeNo lock
var orderLocks sync.Map
var createLock sync.Mutex

// refCountedMutex 带引用计数的互斥锁，确保最后一个使用者才从 map 中删除
type refCountedMutex struct {
	mu       sync.Mutex
	refCount int
}

// LockOrder 尝试对给定订单号加锁
func LockOrder(tradeNo string) {
	createLock.Lock()
	var rcm *refCountedMutex
	if v, ok := orderLocks.Load(tradeNo); ok {
		rcm = v.(*refCountedMutex)
	} else {
		rcm = &refCountedMutex{}
		orderLocks.Store(tradeNo, rcm)
	}
	rcm.refCount++
	createLock.Unlock()
	rcm.mu.Lock()
}

// UnlockOrder 释放给定订单号的锁
func UnlockOrder(tradeNo string) {
	v, ok := orderLocks.Load(tradeNo)
	if !ok {
		return
	}
	rcm := v.(*refCountedMutex)
	rcm.mu.Unlock()

	createLock.Lock()
	rcm.refCount--
	if rcm.refCount == 0 {
		orderLocks.Delete(tradeNo)
	}
	createLock.Unlock()
}

func EpayNotify(c *gin.Context) {
	if !isEpayWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		if err := c.Request.ParseForm(); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to parse POST form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook received request path=%q client_ip=%s method=%s params=%q", c.Request.RequestURI, c.ClientIP(), c.Request.Method, common.GetJsonString(params)))

	if len(params) == 0 {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook params are empty path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay client is not initialized path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		}
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		if err != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		} else {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_status=false", c.Request.RequestURI, c.ClientIP()))
		}
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 webhook 响应写入失败 path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		return
	}
	if !epayCallbackPartnerMatches(client, params) {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.RequestURI, c.ClientIP(), params["pid"]))
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook signature verified trade_no=%s callback_type=%s trade_status=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP(), common.GetJsonString(verifyInfo)))

	if verifyInfo.TradeStatus != epay.StatusTradeSuccess {
		logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 webhook 忽略事件 trade_no=%s callback_type=%s trade_status=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP(), common.GetJsonString(verifyInfo)))
		_, _ = c.Writer.Write([]byte("success"))
		return
	}
	logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 webhook 验签成功 trade_no=%s callback_type=%s trade_status=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP(), common.GetJsonString(verifyInfo)))

	LockOrder(verifyInfo.ServiceTradeNo)
	defer UnlockOrder(verifyInfo.ServiceTradeNo)
	if _, err := model.RechargeEpayVerified(verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.Money, c.ClientIP()); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 充值处理失败 trade_no=%s callback_type=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 充值成功 trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
	if _, writeErr := c.Writer.Write([]byte("success")); writeErr != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
	}
}

func RequestAmount(c *gin.Context) {
	var req AmountRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgInvalidParams)})
		return
	}

	if req.Amount < getMinTopup() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgTopupAmountBelowMin, map[string]any{"Min": getMinTopup()})})
		return
	}
	quote, err := quoteTopUp(req.Amount)
	id := c.GetInt("id")
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.ErrorMessage(c, err)})
		return
	}
	if rejectInvalidTopUpQuote(c, id, quote) {
		return
	}
	if quote.PayMoney <= 0.01 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": common.TranslateMessage(c, i18n.MsgTopupAmountTooLow)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(quote.PayMoney, 'f', 2, 64)})
}

func GetUserTopUps(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchUserTopUps(userId, keyword, pageInfo)
	} else {
		topups, total, err = model.GetUserTopUps(userId, pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

// GetAllTopUps 管理员获取全平台充值记录
func GetAllTopUps(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchAllTopUps(keyword, pageInfo)
	} else {
		topups, total, err = model.GetAllTopUps(pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

type AdminCompleteTopupRequest struct {
	TradeNo string `json:"trade_no"`
}

// AdminCompleteTopUp 管理员补单接口
func AdminCompleteTopUp(c *gin.Context) {
	var req AdminCompleteTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TradeNo == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 订单级互斥，防止并发补单
	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	if err := model.ManualCompleteTopUp(req.TradeNo, c.ClientIP()); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
