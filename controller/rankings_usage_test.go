package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRankingsUserUsageScopesTotalsAndMasksPrivateUsernames(t *testing.T) {
	service.InvalidateRankingsCache()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.QuotaData{}, &model.ScopedQuotaData{}))
	require.NoError(t, db.Create(&model.Channel{Id: 981, Name: "rankings-usage", Status: common.ChannelStatusEnabled}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", Model: "ranking-visible-model", ChannelId: 981, Enabled: true,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id: 2, Username: "bob", Password: "password", AffCode: "rankings-optout-bob",
		Setting: `{"hide_from_rankings":true}`,
	}).Error)
	now := time.Now().Unix()
	start := now - 3600
	end := now
	require.NoError(t, db.Create(&[]model.ScopedQuotaData{
		{UserID: 1, Username: "alice", ModelName: "ranking-visible-model", ModelScope: model.QuotaModelScopeRequested, CreatedAt: now, UseGroup: "team", TokenUsed: 100, Quota: 500000, Count: 1},
		{UserID: 1, Username: "alice", ModelName: "admin-secret-model", ModelScope: model.QuotaModelScopeAdminOnly, CreatedAt: now, UseGroup: "secret", TokenUsed: 0, Quota: 200000, Count: 1},
		{UserID: 2, Username: "bob", ModelName: "ranking-visible-model", ModelScope: model.QuotaModelScopeRequested, CreatedAt: now, UseGroup: "default", TokenUsed: 50, Quota: 300000, Count: 1},
	}).Error)
	model.InvalidatePricingCache()

	requestURL := fmt.Sprintf("/api/rankings?period=custom&start_timestamp=%d&end_timestamp=%d", start, end)
	anonymous := invokeRankingsUsageRequest(t, requestURL, 0, common.RoleGuestUser)
	require.Equal(t, http.StatusOK, anonymous.Code)
	assert.NotContains(t, anonymous.Body.String(), "user_usage")
	assert.NotContains(t, anonymous.Body.String(), "alice")

	regular := invokeRankingsUsageRequest(t, requestURL, 7, common.RoleCommonUser, "team")
	require.Equal(t, http.StatusOK, regular.Code)
	assert.Contains(t, regular.Body.String(), "user_usage")
	assert.NotContains(t, regular.Body.String(), "alice")
	assert.NotContains(t, regular.Body.String(), "bob")
	assert.Contains(t, regular.Body.String(), "a***e")
	assert.NotContains(t, regular.Body.String(), "b***b")
	assert.NotContains(t, regular.Body.String(), "Other users")
	assert.NotContains(t, regular.Body.String(), "Unknown user")
	assert.NotContains(t, regular.Body.String(), "admin-secret-model")
	assert.NotContains(t, regular.Body.String(), "user_id")

	admin := invokeRankingsUsageRequest(t, requestURL, 9, common.RoleAdminUser)
	require.Equal(t, http.StatusOK, admin.Code)
	assert.Contains(t, admin.Body.String(), "alice")
	assert.NotContains(t, admin.Body.String(), `"username":"bob"`)
	assert.NotContains(t, admin.Body.String(), "a***e")
	var regularPayload struct {
		Data service.RankingsResponse `json:"data"`
	}
	var adminPayload struct {
		Data service.RankingsResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(regular.Body.Bytes(), &regularPayload))
	require.NoError(t, common.Unmarshal(admin.Body.Bytes(), &adminPayload))
	require.NotNil(t, regularPayload.Data.UserUsage)
	require.NotNil(t, adminPayload.Data.UserUsage)
	// The regular viewer belongs to "team" only, and bob opted out. Alice's
	// team row is shown with the scoping-adjusted share; bob stays hidden for
	// both regular viewers and administrators.
	require.Len(t, regularPayload.Data.UserUsage.Users, 1)
	require.Len(t, adminPayload.Data.UserUsage.Users, 1)
	assert.Equal(t, "a***e", regularPayload.Data.UserUsage.Users[0].Username)
	assert.Len(t, regularPayload.Data.UserUsage.Users[0].Groups, 1)
	assert.Equal(t, "team", regularPayload.Data.UserUsage.Users[0].Groups[0].UseGroup)
	require.Len(t, adminPayload.Data.UserUsage.Users[0].Groups, 2)
	// The section header uses the same scoped rows as the list, so it cannot
	// disclose aggregate usage from groups the regular viewer cannot inspect.
	assert.Equal(t, regularPayload.Data.UserUsage.Users[0].TotalTokens, regularPayload.Data.UserUsage.TotalTokens)
	assert.Equal(t, regularPayload.Data.UserUsage.Users[0].TotalQuota, regularPayload.Data.UserUsage.TotalQuota)
	assert.Equal(t, regularPayload.Data.UserUsage.Users[0].TotalUSD, regularPayload.Data.UserUsage.TotalUSD)
	assert.Greater(t, adminPayload.Data.UserUsage.TotalQuota, regularPayload.Data.UserUsage.TotalQuota)
	assert.Equal(t, int64(700000), adminPayload.Data.UserUsage.TotalQuota)
	// Per-model usage follows the same viewer visibility as the main
	// leaderboard: the session admin sees the admin-only model name while
	// regular viewers get it folded into "Others".
	adminModelsByUsername := make(map[string][]service.RankingUserModel, len(adminPayload.Data.UserUsage.Users))
	for _, user := range adminPayload.Data.UserUsage.Users {
		adminModelsByUsername[user.Username] = user.Models
	}
	require.Len(t, adminModelsByUsername["alice"], 2)
	assert.Equal(t, "ranking-visible-model", adminModelsByUsername["alice"][0].ModelName)
	assert.Equal(t, "admin-secret-model", adminModelsByUsername["alice"][1].ModelName)
	regularModelsByUsername := make(map[string][]service.RankingUserModel, len(regularPayload.Data.UserUsage.Users))
	for _, user := range regularPayload.Data.UserUsage.Users {
		regularModelsByUsername[user.Username] = user.Models
	}
	// Group scoping drops alice's secret-group row, so the redacted viewer
	// only sees the model usage recorded against the "team" group.
	require.Len(t, regularModelsByUsername["a***e"], 1)
	assert.Equal(t, "ranking-visible-model", regularModelsByUsername["a***e"][0].ModelName)
	assert.Equal(t, adminModelsByUsername["alice"][0].TotalQuota, regularModelsByUsername["a***e"][0].TotalQuota)
	assert.Equal(t, adminModelsByUsername["alice"][0].TotalTokens, regularModelsByUsername["a***e"][0].TotalTokens)

	// A scoped regular viewer keeps the visible row's absolute numbers: the
	// team row matches the admin's top group row exactly.
	adminUser := adminPayload.Data.UserUsage.Users[0]
	regularUser := regularPayload.Data.UserUsage.Users[0]
	assert.Equal(t, adminUser.Groups[0].TotalTokens, regularUser.TotalTokens)
	assert.Equal(t, adminUser.Groups[0].TotalQuota, regularUser.TotalQuota)
	assert.Equal(t, "team", adminUser.Groups[0].UseGroup)
	assert.Equal(t, adminUser.Groups[0].TotalQuota, regularUser.Groups[0].TotalQuota)

	patAdminRecorder := httptest.NewRecorder()
	patAdminContext, _ := gin.CreateTestContext(patAdminRecorder)
	patAdminContext.Request = httptest.NewRequest(http.MethodGet, requestURL, nil)
	patAdminContext.Set("id", 9)
	patAdminContext.Set("role", common.RoleAdminUser)
	patAdminContext.Set("use_access_token", true)
	// PAT-authenticated admins fail the dashboard-session check, so they get
	// the masked, group-scoped view like any regular user. Their memberships
	// come from the user cache in production; emulate "team" here.
	common.SetContextKey(patAdminContext, constant.ContextKeyUserGroups, []string{"team"})
	GetRankings(patAdminContext)
	require.Equal(t, http.StatusOK, patAdminRecorder.Code)
	assert.NotContains(t, patAdminRecorder.Body.String(), "\"username\":\"alice\"")
	assert.Contains(t, patAdminRecorder.Body.String(), "a***e")
	assert.NotContains(t, patAdminRecorder.Body.String(), "admin-secret-model")

	// The same resolved range has separate cache entries for each viewer level.
	assert.NotEqual(t, regular.Body.String(), admin.Body.String())
}

func TestRankingsCustomPeriodRejectsMissingAndReversedEndpoints(t *testing.T) {
	service.InvalidateRankingsCache()
	setupModelListControllerTestDB(t)

	missing := invokeRankingsUsageRequest(t, "/api/rankings?period=custom", 0, common.RoleGuestUser)
	assert.Equal(t, http.StatusBadRequest, missing.Code)

	reversed := invokeRankingsUsageRequest(t, "/api/rankings?period=custom&start_timestamp=200&end_timestamp=100", 0, common.RoleGuestUser)
	assert.Equal(t, http.StatusBadRequest, reversed.Code)
}

func TestRankingsModelUsageScopesAllStatisticsToViewerGroups(t *testing.T) {
	service.InvalidateRankingsCache()
	t.Cleanup(service.InvalidateRankingsCache)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.QuotaData{}, &model.ScopedQuotaData{}))
	require.NoError(t, db.Create(&model.Channel{Id: 982, Name: "rankings-groups", Status: common.ChannelStatusEnabled}).Error)
	for _, name := range []string{"ranking-model-a", "ranking-model-b", "ranking-hidden-model"} {
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: name, ChannelId: 982, Enabled: true}).Error)
	}
	// The same public model has usage in both assigned and unassigned groups.
	// Legacy rows must obey the same group filter even when their names are redacted.
	require.NoError(t, db.Create(&[]model.QuotaData{
		{Username: "alice", ModelName: "ranking-model-a", CreatedAt: 7201, UseGroup: "team-a", TokenUsed: 10, Quota: 50000, Count: 1},
		{Username: "alice", ModelName: "ranking-hidden-model", CreatedAt: 7201, UseGroup: "secret", TokenUsed: 700, Quota: 700000, Count: 1},
		{Username: "alice", ModelName: "ranking-hidden-model", CreatedAt: 7201, TokenUsed: 800, Quota: 800000, Count: 1},
		{Username: "alice", ModelName: "ranking-model-a", CreatedAt: 3601, UseGroup: "team-a", TokenUsed: 5, Quota: 25000, Count: 1},
		{Username: "alice", ModelName: "ranking-hidden-model", CreatedAt: 3601, UseGroup: "secret", TokenUsed: 800, Quota: 800000, Count: 1},
	}).Error)
	require.NoError(t, db.Create(&[]model.ScopedQuotaData{
		{Username: "alice", ModelName: "ranking-model-a", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 7201, UseGroup: "team-a", TokenUsed: 100, Quota: 500000, Count: 1},
		{Username: "bob", ModelName: "ranking-model-b", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 7201, UseGroup: "team-b", TokenUsed: 50, Quota: 250000, Count: 1},
		{Username: "alice", ModelName: "ranking-model-a", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 7201, UseGroup: "secret", TokenUsed: 900, Quota: 900000, Count: 1},
		{Username: "secret", ModelName: "ranking-hidden-model", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 7201, UseGroup: "secret", TokenUsed: 1000, Quota: 1000000, Count: 1},
		{Username: "unknown", ModelName: "ranking-hidden-model", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 7201, TokenUsed: 600, Quota: 600000, Count: 1},
		{Username: "alice", ModelName: "ranking-model-a", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 3601, UseGroup: "team-a", TokenUsed: 50, Quota: 250000, Count: 1},
		{Username: "bob", ModelName: "ranking-model-b", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 3601, UseGroup: "team-b", TokenUsed: 25, Quota: 125000, Count: 1},
		{Username: "secret", ModelName: "ranking-model-b", ModelScope: model.QuotaModelScopeRequested, CreatedAt: 3601, UseGroup: "secret", TokenUsed: 2000, Quota: 2000000, Count: 1},
	}).Error)
	model.InvalidatePricingCache()

	const requestURL = "/api/rankings?period=custom&start_timestamp=7200&end_timestamp=10799"
	var firstSnapshot service.RankingsResponse
	for _, test := range []struct {
		name   string
		groups []string
		tokens int64
		quota  int64
		models int
	}{
		{name: "all memberships", groups: []string{"team-a", "team-b"}, tokens: 160, quota: 800000, models: 3},
		{name: "different memberships", groups: []string{"team-b"}, tokens: 50, quota: 250000, models: 1},
		{name: "no memberships", groups: nil},
		{name: "blank memberships", groups: []string{"", " "}},
		{name: "canonical memberships", groups: []string{"team-b", "team-a", "team-a"}, tokens: 160, quota: 800000, models: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := invokeRankingsUsageRequest(t, requestURL, 7, common.RoleCommonUser, test.groups...)
			require.Equal(t, http.StatusOK, recorder.Code)
			var payload rankingsVisibilityResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
			require.True(t, payload.Success)
			data := payload.Data
			assert.Equal(t, test.tokens, data.TotalTokens)
			assert.Equal(t, test.quota, data.TotalQuota)
			assert.InDelta(t, float64(test.quota)/common.GetQuotaPerUnit(), data.TotalUSD, 0.000001)
			require.Len(t, data.Models, test.models)
			assert.NotContains(t, recorder.Body.String(), "ranking-hidden-model")
			var modelTokens, modelQuota, vendorTokens, vendorQuota, historyTokens, historyQuota, vendorHistoryTokens, vendorHistoryQuota int64
			for _, item := range data.Models {
				modelTokens += item.TotalTokens
				modelQuota += item.TotalQuota
				assert.Equal(t, float64(100), item.GrowthPct)
				require.NotNil(t, item.PreviousRank)
				assert.Equal(t, item.Rank, *item.PreviousRank)
			}
			for _, item := range data.Vendors {
				vendorTokens += item.TotalTokens
				vendorQuota += item.TotalQuota
				assert.Equal(t, float64(100), item.GrowthPct)
			}
			for _, point := range data.ModelsHistory.Points {
				historyTokens += point.Tokens
				historyQuota += point.Quota
			}
			for _, point := range data.VendorShareHistory.Points {
				vendorHistoryTokens += point.Tokens
				vendorHistoryQuota += point.Quota
			}
			assert.Equal(t, test.tokens, modelTokens)
			assert.Equal(t, test.quota, modelQuota)
			assert.Equal(t, test.tokens, vendorTokens)
			assert.Equal(t, test.quota, vendorQuota)
			assert.Equal(t, test.tokens, historyTokens)
			assert.Equal(t, test.quota, historyQuota)
			assert.Equal(t, test.tokens, vendorHistoryTokens)
			assert.Equal(t, test.quota, vendorHistoryQuota)
			assert.Empty(t, data.TopMovers)
			assert.Empty(t, data.TopDroppers)
			require.NotNil(t, data.UserUsage)
			assert.Equal(t, test.tokens, data.UserUsage.TotalTokens)
			assert.Equal(t, test.quota, data.UserUsage.TotalQuota)
			if test.tokens == 0 {
				assert.Empty(t, data.UserUsage.Users)
				assert.Empty(t, data.ModelsHistory.Models)
				assert.Empty(t, data.VendorShareHistory.Vendors)
			}
			if test.name == "all memberships" {
				firstSnapshot = data
			} else if test.name == "canonical memberships" {
				assert.Equal(t, firstSnapshot, data)
			}
		})
	}

	admin := invokeRankingsUsageRequest(t, requestURL, 9, common.RoleAdminUser)
	require.Equal(t, http.StatusOK, admin.Code)
	var adminPayload rankingsVisibilityResponse
	require.NoError(t, common.Unmarshal(admin.Body.Bytes(), &adminPayload))
	assert.Equal(t, int64(4160), adminPayload.Data.TotalTokens)
	assert.Equal(t, int64(4800000), adminPayload.Data.TotalQuota)
	assert.Contains(t, admin.Body.String(), "ranking-hidden-model")
}

func TestRankingsCustomPeriodAcceptsExactly366Days(t *testing.T) {
	service.InvalidateRankingsCache()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.QuotaData{}, &model.ScopedQuotaData{}))

	end := time.Now().Unix()
	start := end - int64(366*24*time.Hour/time.Second) + 1
	boundaryURL := fmt.Sprintf("/api/rankings?period=custom&start_timestamp=%d&end_timestamp=%d", start, end)
	boundary := invokeRankingsUsageRequest(t, boundaryURL, 0, common.RoleGuestUser)
	assert.Equal(t, http.StatusOK, boundary.Code)

	tooLongURL := fmt.Sprintf("/api/rankings?period=custom&start_timestamp=%d&end_timestamp=%d", start-1, end)
	tooLong := invokeRankingsUsageRequest(t, tooLongURL, 0, common.RoleGuestUser)
	assert.Equal(t, http.StatusBadRequest, tooLong.Code)
}

func invokeRankingsUsageRequest(t *testing.T, requestURL string, userID int, role int, groups ...string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, requestURL, nil)
	ctx.Set("id", userID)
	ctx.Set("role", role)
	if userID > 0 {
		ctx.Set("session_id", fmt.Sprintf("ranking-session-%d", userID))
		ctx.Set("auth_version", int64(1))
		ctx.Set("session_version", int64(1))
		common.SetContextKey(ctx, constant.ContextKeyUserGroups, groups)
	}
	GetRankings(ctx)
	return recorder
}
