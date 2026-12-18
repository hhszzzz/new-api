package controller

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/group_rate_limit_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type wechatLoginResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

const (
	wechatLoginFlowCookieName       = "new_api_wechat_login_flow"
	secureWeChatLoginFlowCookieName = "__Host-new_api_wechat_login_flow"
	wechatLoginFlowLifetime         = 10 * time.Minute
)

func currentWeChatLoginFlowCookieName() string {
	if common.SessionCookieSecure {
		return secureWeChatLoginFlowCookieName
	}
	return wechatLoginFlowCookieName
}

func getOrCreateWeChatLoginFlowSession(c *gin.Context) (string, error) {
	cookieName := currentWeChatLoginFlowCookieName()
	sessionID := ""
	if cookieValue, err := c.Cookie(cookieName); err == nil {
		if decoded, decodeErr := base64.RawURLEncoding.DecodeString(cookieValue); decodeErr == nil && len(decoded) == model.AuthFlowTokenBytes {
			sessionID = cookieValue
		}
	}

	if sessionID == "" {
		random := make([]byte, model.AuthFlowTokenBytes)
		if _, err := rand.Read(random); err != nil {
			return "", fmt.Errorf("generate WeChat login flow session: %w", err)
		}
		sessionID = base64.RawURLEncoding.EncodeToString(random)
	}
	expiresAt := time.Now().Add(wechatLoginFlowLifetime)
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     cookieName,
		Value:    sessionID,
		Path:     "/",
		MaxAge:   int(wechatLoginFlowLifetime.Seconds()),
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   common.SessionCookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
	return sessionID, nil
}

func wechatLoginFlowSessionBinding(sessionID string) string {
	return common.GenerateHMACWithKey([]byte("wechat-login-flow-v1:"+common.SessionSecret), sessionID)
}

func clearWeChatLoginFlowSession(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     currentWeChatLoginFlowCookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   common.SessionCookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

// WeChatLoginState creates one-time login state bound to a short-lived,
// HttpOnly pre-authentication cookie. The authenticated session is created
// separately after the state is consumed.
func WeChatLoginState(c *gin.Context) {
	if !common.WeChatAuthEnabled {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, map[string]any{"Provider": i18n.Key(i18n.MsgOAuthProviderWeChat)})
		return
	}
	sessionID, err := getOrCreateWeChatLoginFlowSession(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	state, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeWeChatLogin,
		Provider:  "wechat",
		Intent:    model.AuthFlowIntentLogin,
		SessionId: wechatLoginFlowSessionBinding(sessionID),
		ExpiresAt: time.Now().Add(wechatLoginFlowLifetime),
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	setAuthNoStore(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    gin.H{"state": state},
	})
}

func getWeChatIdByCode(code string) (string, error) {
	if code == "" {
		return "", i18n.NewError(i18n.MsgInvalidParams, nil)
	}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/wechat/user?code=%s", common.WeChatServerAddress, url.QueryEscape(code)), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", common.WeChatServerToken)
	client := http.Client{
		Timeout: 5 * time.Second,
	}
	httpResponse, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer httpResponse.Body.Close()
	var res wechatLoginResponse
	err = common.DecodeJson(httpResponse.Body, &res)
	if err != nil {
		return "", err
	}
	if !res.Success {
		return "", errors.New(res.Message)
	}
	if res.Data == "" {
		return "", i18n.NewError(i18n.MsgUserVerificationCodeError, nil)
	}
	return res.Data, nil
}

func WeChatAuth(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		writeAccountStatusError(c, http.StatusGone, "WeChat login requires a browser-initiated POST")
		return
	}
	if !common.WeChatAuthEnabled {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, map[string]any{"Provider": i18n.Key(i18n.MsgOAuthProviderWeChat)})
		return
	}
	var request struct {
		Code             string `json:"code"`
		State            string `json:"state"`
		RegistrationCode string `json:"registration_code"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	code := strings.TrimSpace(request.Code)
	registrationCode := strings.TrimSpace(request.RegistrationCode)
	if code == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	flowSessionID, err := c.Cookie(currentWeChatLoginFlowCookieName())
	if err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "State parameter is empty or mismatched")
		return
	}
	if _, err := model.ConsumeAuthFlow(request.State, model.AuthFlowMatch{
		Purpose:   model.AuthFlowPurposeWeChatLogin,
		Provider:  "wechat",
		Intent:    model.AuthFlowIntentLogin,
		SessionId: wechatLoginFlowSessionBinding(flowSessionID),
	}); err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "State parameter is empty or mismatched")
		return
	}
	clearWeChatLoginFlowSession(c)
	wechatId, err := getWeChatIdByCode(code)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user := model.User{
		WeChatId: wechatId,
	}
	if model.IsWeChatIdAlreadyTaken(wechatId) {
		err := user.FillUserByWeChatId()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserWeChatIdEmpty)
			return
		}
		if user.Id == 0 {
			common.ApiErrorI18n(c, i18n.MsgOAuthUserDeleted)
			return
		}
	} else {
		if common.RegisterEnabled {
			registrationCodesRequired := false
			if rateLimitSettings := group_rate_limit_setting.GetSettingSnapshot(); rateLimitSettings != nil {
				registrationCodesRequired = rateLimitSettings.RegistrationCodeRequired
			}
			if registrationCodesRequired && (registrationCode == "" || len(registrationCode) > maxRegistrationCodeLength) {
				common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
				return
			}
			user.Username = "wechat_" + strconv.Itoa(model.GetMaxUserId()+1)
			user.DisplayName = "WeChat User"
			user.Role = common.RoleCommonUser
			user.Status = common.UserStatusEnabled

			if registrationCodesRequired {
				err = user.InsertWithRegistrationCode(model.RedemptionCodeDigest(registrationCode), 0)
			} else {
				err = user.Insert(0)
			}
			if err != nil {
				common.SysError("failed to register WeChat user: " + err.Error())
				common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
				return
			}
		} else {
			common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
			return
		}
	}

	if user.Status != common.UserStatusEnabled {
		common.ApiErrorI18n(c, i18n.MsgOAuthUserBanned)
		return
	}
	setupLogin(&user, nil, c)
}

type wechatBindRequest struct {
	Code string `json:"code"`
}

func WeChatBind(c *gin.Context) {
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	succeeded, notificationFailed := false, false
	defer func() {
		recordUserSecurityAudit(c, identity.UserID, "user.binding_bind", map[string]any{"provider": "wechat", "success": succeeded, "notification_failed": notificationFailed})
	}()
	if !common.WeChatAuthEnabled {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, map[string]any{"Provider": i18n.Key(i18n.MsgOAuthProviderWeChat)})
		return
	}
	var req wechatBindRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	code := strings.TrimSpace(req.Code)
	context, err := common.Marshal(service.AccountBindingContext{Provider: "wechat", Code: code})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: context}) == nil {
		return
	}
	wechatId, err := getWeChatIdByCode(code)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if model.IsWeChatIdAlreadyTaken(wechatId) {
		common.ApiErrorI18n(c, i18n.MsgOAuthAlreadyBound, map[string]any{"Provider": i18n.Key(i18n.MsgOAuthProviderWeChat)})
		return
	}
	// 只更新绑定列，避免完整用户快照覆盖并发的封禁、降权或分组变更。
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		return model.UpdateUserBindColumnForSessionWithTx(tx, identity, "wechat_id", wechatId)
	}); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	succeeded = true
	user, err := model.GetUserById(identity.UserID, false)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	notificationFailed = service.NotifyAccountSecurityChange(service.AccountMailLanguage(c, user.Id), user.Email, i18n.MsgSecurityEventWeChatLinked) != nil
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    gin.H{"notification_warning": notificationFailed},
	})
	return
}
