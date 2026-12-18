package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWeChatLoginIsPostOnlyAndOriginBound(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	previousEnabled := common.WeChatAuthEnabled
	previousAddress := common.WeChatServerAddress
	previousSecure := common.SessionCookieSecure
	previousTrustedOrigins := common.SessionCookieTrustedURLs
	common.WeChatAuthEnabled = true
	common.SessionCookieSecure = true
	common.SessionCookieTrustedURLs = nil
	require.NoError(t, model.DB.Model(user).Update("wechat_id", "bound-wechat-csrf-test").Error)
	t.Cleanup(func() {
		common.WeChatAuthEnabled = previousEnabled
		common.WeChatServerAddress = previousAddress
		common.SessionCookieSecure = previousSecure
		common.SessionCookieTrustedURLs = previousTrustedOrigins
	})

	providerCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls++
		assert.Equal(t, "valid-wechat-code", r.URL.Query().Get("code"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":"bound-wechat-csrf-test"}`))
	}))
	t.Cleanup(upstream.Close)
	common.WeChatServerAddress = upstream.URL

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/oauth/wechat", WeChatAuth)
	router.POST("/api/oauth/wechat/state", middleware.BrowserOriginGuard(), WeChatLoginState)
	router.POST("/api/oauth/wechat", middleware.BrowserOriginGuard(), WeChatAuth)
	const targetOrigin = "https://panel.example.test"
	activeSessions := func() int64 {
		count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
		require.NoError(t, err)
		return count
	}
	initialSessions := activeSessions()

	getRequest := httptest.NewRequest(http.MethodGet, targetOrigin+"/api/oauth/wechat?code=valid-wechat-code", nil)
	getResponse := httptest.NewRecorder()
	router.ServeHTTP(getResponse, getRequest)
	assert.Equal(t, http.StatusGone, getResponse.Code)
	assert.Empty(t, getResponse.Header().Values("Set-Cookie"))
	assert.Zero(t, providerCalls, "GET must not exchange the WeChat code")
	assert.Equal(t, initialSessions, activeSessions(), "GET must not issue a login session")

	crossOriginStateRequest := httptest.NewRequest(http.MethodPost, targetOrigin+"/api/oauth/wechat/state", strings.NewReader(`{}`))
	crossOriginStateRequest.Header.Set("Origin", "https://attacker.example")
	crossOriginStateRequest.Header.Set("Content-Type", "application/json")
	crossOriginStateResponse := httptest.NewRecorder()
	router.ServeHTTP(crossOriginStateResponse, crossOriginStateRequest)
	assert.Equal(t, http.StatusForbidden, crossOriginStateResponse.Code)
	assert.Empty(t, crossOriginStateResponse.Header().Values("Set-Cookie"))
	assert.Zero(t, providerCalls, "cross-origin state request must not reach the provider")
	assert.Equal(t, initialSessions, activeSessions(), "cross-origin state request must not issue a login session")

	startLogin := func(t *testing.T) (string, *http.Cookie) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, targetOrigin+"/api/oauth/wechat/state", strings.NewReader(`{}`))
		request.Header.Set("Origin", targetOrigin)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var result struct {
			Success bool `json:"success"`
			Data    struct {
				State string `json:"state"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.NotEmpty(t, result.Data.State)
		cookies := response.Result().Cookies()
		require.Len(t, cookies, 1)
		assert.Equal(t, secureWeChatLoginFlowCookieName, cookies[0].Name)
		assert.True(t, cookies[0].Secure)
		assert.True(t, cookies[0].HttpOnly)
		assert.Equal(t, http.SameSiteStrictMode, cookies[0].SameSite)
		assert.Equal(t, "/", cookies[0].Path)
		flow, err := model.GetAuthFlow(result.Data.State, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeWeChatLogin, Provider: "wechat"})
		require.NoError(t, err)
		assert.Equal(t, wechatLoginFlowSessionBinding(cookies[0].Value), flow.SessionId)
		assert.NotEqual(t, cookies[0].Value, flow.SessionId, "persist only a keyed binding, not the pre-auth session secret")
		return result.Data.State, cookies[0]
	}

	state, flowCookie := startLogin(t)
	requestBody, err := common.Marshal(map[string]string{"code": "valid-wechat-code", "state": state})
	require.NoError(t, err)
	crossOriginRequest := httptest.NewRequest(http.MethodPost, targetOrigin+"/api/oauth/wechat", strings.NewReader(string(requestBody)))
	crossOriginRequest.Header.Set("Origin", "https://attacker.example")
	crossOriginRequest.Header.Set("Content-Type", "application/json")
	crossOriginRequest.AddCookie(flowCookie)
	crossOriginResponse := httptest.NewRecorder()
	router.ServeHTTP(crossOriginResponse, crossOriginRequest)
	assert.Equal(t, http.StatusForbidden, crossOriginResponse.Code)
	assert.Empty(t, crossOriginResponse.Header().Values("Set-Cookie"))
	assert.Zero(t, providerCalls, "cross-origin POST must be rejected before the provider call")
	assert.Equal(t, initialSessions, activeSessions(), "cross-origin POST must not issue a login session")

	state, flowCookie = startLogin(t)
	requestBody, err = common.Marshal(map[string]string{"code": "valid-wechat-code", "state": state})
	require.NoError(t, err)
	sameOriginRequest := httptest.NewRequest(http.MethodPost, targetOrigin+"/api/oauth/wechat", strings.NewReader(string(requestBody)))
	sameOriginRequest.Header.Set("Origin", targetOrigin)
	sameOriginRequest.Header.Set("Content-Type", "application/json")
	sameOriginRequest.AddCookie(flowCookie)
	sameOriginResponse := httptest.NewRecorder()
	router.ServeHTTP(sameOriginResponse, sameOriginRequest)
	assert.Equal(t, http.StatusOK, sameOriginResponse.Code, sameOriginResponse.Body.String())
	var loginResult struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(sameOriginResponse.Body.Bytes(), &loginResult))
	assert.True(t, loginResult.Success)
	assert.Equal(t, 1, providerCalls)
	assert.Equal(t, initialSessions+1, activeSessions(), "same-origin POST should issue a new login session")
	clearedFlowCookie := sameOriginResponse.Result().Cookies()[0]
	assert.Equal(t, secureWeChatLoginFlowCookieName, clearedFlowCookie.Name)
	assert.Empty(t, clearedFlowCookie.Value)
	assert.Less(t, clearedFlowCookie.MaxAge, 0)
}
