package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestIsHardQuotaExhaustionRequiresAnExplicitQuotaSignal(t *testing.T) {
	settings := &hostdto.ChannelQuotaCooldown{Enabled: true, MatchPhrases: []string{"Plan daily requests exhausted"}}
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{name: "daily provider message", status: http.StatusTooManyRequests, body: "Free model daily limit reached: model-a", want: true},
		{name: "daily request limit reached", status: http.StatusTooManyRequests, body: "You have reached your daily request limit", want: true},
		{name: "custom phrase", status: http.StatusTooManyRequests, body: "Plan daily requests exhausted", want: true},
		{name: "ordinary rate limit", status: http.StatusTooManyRequests, body: "Rate limit exceeded, retry after 2 seconds", want: false},
		{name: "quota description without exhaustion", status: http.StatusTooManyRequests, body: "Your daily quota is 200 requests", want: false},
		{name: "API key hard quota", status: http.StatusTooManyRequests, body: "API key limit exceeded", want: true},
		{name: "phrase on success", status: http.StatusOK, body: "Free model daily limit reached", want: false},
		{name: "generic quota on a bad request", status: http.StatusBadRequest, body: "Your current quota is exceeded", want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			apiErr := types.NewOpenAIError(errors.New(test.body), types.ErrorCodeBadResponseStatusCode, test.status)
			assert.Equal(t, test.want, IsHardQuotaExhaustion(apiErr, settings))
		})
	}
}

func TestQuotaCooldownUntilUsesConfiguredModeAndUpstreamReset(t *testing.T) {
	location, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	now := time.Date(2026, 12, 17, 23, 59, 0, 0, location)

	daily := &hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeDaily,
		DailyResetTime: "00:00", Timezone: location.String(), FallbackDurationSeconds: 3600,
	}
	assert.Equal(t, time.Date(2026, 12, 18, 0, 0, 0, 0, location).Unix(), quotaCooldownUntil(daily, nil, now))

	upstream := &hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeUpstream, FallbackDurationSeconds: 300,
	}
	assert.Equal(t, now.Add(120*time.Second).Unix(), quotaCooldownUntil(upstream, map[string]string{"retry-after": "120"}, now))
	assert.Equal(t, now.Add(5*time.Minute).Unix(), quotaCooldownUntil(upstream, map[string]string{"retry-after": "invalid"}, now))

	fixed := &hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeFixed, DurationSeconds: 600,
	}
	assert.Equal(t, now.Add(10*time.Minute).Unix(), quotaCooldownUntil(fixed, nil, now))
}

func TestParseUpstreamQuotaResetSupportsAbsoluteAndRelativeHeaders(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	resetAt := now.Add(30 * time.Minute)
	for _, test := range []struct {
		name   string
		header string
		value  string
		want   time.Time
		wantOK bool
	}{
		{name: "request reset epoch", header: "x-ratelimit-reset-requests", value: strconv.FormatInt(resetAt.Unix(), 10), want: resetAt, wantOK: true},
		{name: "anthropic reset timestamp", header: "anthropic-ratelimit-requests-reset", value: resetAt.Format(time.RFC3339), want: resetAt, wantOK: true},
		{name: "retry after seconds", header: "retry-after", value: "90", want: now.Add(90 * time.Second), wantOK: true},
		{name: "retry after HTTP date", header: "retry-after", value: resetAt.Format(http.TimeFormat), want: resetAt, wantOK: true},
		{name: "reject reset beyond safety bound", header: "retry-after", value: strconv.Itoa(31 * 24 * 60 * 60)},
		{name: "reject malformed reset", header: "x-ratelimit-reset", value: "later"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := parseUpstreamQuotaReset(map[string]string{test.header: test.value}, now)
			assert.Equal(t, test.wantOK, ok)
			if test.wantOK {
				assert.Equal(t, test.want.Unix(), got.Unix())
			}
		})
	}
}

func TestContainsModelIdentifierRequiresWholeModelName(t *testing.T) {
	assert.True(t, containsModelIdentifier("quota exhausted for GPT-4", "gpt-4"))
	assert.True(t, containsModelIdentifier("quota exhausted for org/model@v2", "org/model@v2"))
	assert.False(t, containsModelIdentifier("quota exhausted for gpt-4o", "gpt-4"))
	assert.False(t, containsModelIdentifier("quota exhausted for model-a-pro", "model-a"))
}

func TestApplyQuotaCooldownPersistsOnlySecretFreeModelScope(t *testing.T) {
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMemoryCache := common.MemoryCacheEnabled
	previousMaster := common.IsMasterNode
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.SystemTask{}))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled = false
	common.IsMasterNode = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.MemoryCacheEnabled = previousMemoryCache
		common.IsMasterNode = previousMaster
		sqlDB, sqlErr := db.DB()
		if sqlErr == nil {
			_ = sqlDB.Close()
		}
	})

	channel := &model.Channel{
		Type: 1, Name: "quota-cooldown-test", Key: "secret-provider-key",
		Status: common.ChannelStatusEnabled, Group: "default", Models: "model-a",
	}
	channel.SetOtherSettings(hostdto.ChannelOtherSettings{QuotaCooldown: &hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeFixed, DurationSeconds: 3600,
	}})
	require.NoError(t, channel.ValidateSettings())
	require.NoError(t, db.Create(channel).Error)

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("group", "default")
	ctx.Set("original_model", "model-a")
	apiErr := types.NewOpenAIError(errors.New("Free model daily limit reached: provider-model-a"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	info := &relaycommon.RelayInfo{
		UsingGroup: "default", OriginModelName: "model-a",
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "provider-model-a", ApiKey: "secret-provider-key"},
	}
	assert.True(t, ApplyQuotaCooldown(ctx, types.ChannelError{ChannelId: channel.Id, UsingKey: info.ApiKey}, apiErr, info))
	assert.True(t, ApplyQuotaCooldown(ctx, types.ChannelError{ChannelId: channel.Id, UsingKey: info.ApiKey}, apiErr, info), "one relay attempt should apply a quota cooldown only once")
	assert.True(t, QuotaCooldownApplied(ctx, apiErr))
	assert.False(t, QuotaCooldownApplied(ctx, types.NewOpenAIError(errors.New("other failure"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)), "the cached result belongs only to the error that triggered it")
	decision := DecideRelayRetry(ctx, apiErr, 3)
	assert.Equal(t, "stop", decision.Action)
	assert.Equal(t, "quota_cooldown", decision.Reason)
	RecordPolicyFailure(ctx, channel.Id, apiErr, decision)
	events := RequestPolicy(ctx).Events()
	require.Len(t, events, 2)
	assert.Equal(t, "quota_cooldown_requested", events[1].Health)

	stored, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	require.Len(t, stored.QuotaCooldowns(), 1)
	assert.Equal(t, hostdto.ChannelQuotaCooldownScopeModel, stored.QuotaCooldowns()[0].Scope)
	assert.Empty(t, stored.QuotaCooldowns()[0].Group)
	assert.Equal(t, "model-a", stored.QuotaCooldowns()[0].Model)
	assert.Equal(t, "provider-model-a", stored.QuotaCooldowns()[0].UpstreamModel)
	assert.Empty(t, stored.QuotaCooldowns()[0].CredentialFingerprint)
	assert.True(t, stored.IsQuotaCoolingForModel("another-group", "model-a", time.Now()))
	assert.NotContains(t, stored.OtherInfo, info.ApiKey)

	apiKeyErr := types.NewOpenAIError(errors.New("API key limit exceeded"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	assert.True(t, ApplyQuotaCooldown(ctx, types.ChannelError{ChannelId: channel.Id, UsingKey: info.ApiKey}, apiKeyErr, info))
	apiKeyDecision := DecideRelayRetry(ctx, apiKeyErr, 3)
	assert.Equal(t, PolicyDecision{Action: "stop", Reason: "quota_cooldown", Source: "upstream"}, apiKeyDecision)
	RecordPolicyFailure(ctx, channel.Id, apiKeyErr, apiKeyDecision)
	events = RequestPolicy(ctx).Events()
	assert.Equal(t, "quota_cooldown_requested", events[len(events)-1].Health, "credential-scoped cooldowns use the same health event")
	stored, err = model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	states := stored.QuotaCooldowns()
	require.Len(t, states, 2)
	var credentialFingerprint string
	for _, state := range states {
		if state.Scope == hostdto.ChannelQuotaCooldownScopeCredential {
			credentialFingerprint = state.CredentialFingerprint
		}
	}
	assert.Equal(t, model.ChannelCredentialFingerprint(info.ApiKey), credentialFingerprint)
	assert.True(t, stored.IsCredentialQuotaCooling("another-group", "model-a", info.ApiKey, time.Now()))
	assert.NotContains(t, stored.OtherInfo, info.ApiKey)
}

func TestQuotaCooldownModeValidation(t *testing.T) {
	for _, test := range []struct {
		name     string
		settings hostdto.ChannelQuotaCooldown
		wantErr  bool
	}{
		{name: "disabled legacy setting", settings: hostdto.ChannelQuotaCooldown{}},
		{name: "fixed duration", settings: hostdto.ChannelQuotaCooldown{Enabled: true, Mode: "fixed", DurationSeconds: 60}},
		{name: "daily needs timezone", settings: hostdto.ChannelQuotaCooldown{Enabled: true, Mode: "daily_reset", DailyResetTime: "00:00", Timezone: "UTC", FallbackDurationSeconds: 60}},
		{name: "invalid daily time", settings: hostdto.ChannelQuotaCooldown{Enabled: true, Mode: "daily_reset", DailyResetTime: "24:00", Timezone: "UTC", FallbackDurationSeconds: 60}, wantErr: true},
		{name: "upstream fallback", settings: hostdto.ChannelQuotaCooldown{Enabled: true, Mode: "upstream_reset", FallbackDurationSeconds: 120}},
		{name: "invalid fallback", settings: hostdto.ChannelQuotaCooldown{Enabled: true, Mode: "upstream_reset", FallbackDurationSeconds: 1}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.settings.Validate()
			if test.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}

	assert.NoError(t, (&hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeFixed,
		DurationSeconds: 60, MatchPhrases: []string{strings.Repeat("配额", 128)},
	}).Validate(), "256 Unicode characters should fit the configured phrase limit")
	assert.Error(t, (&hostdto.ChannelQuotaCooldown{
		Enabled: true, Mode: hostdto.ChannelQuotaCooldownModeFixed,
		DurationSeconds: 60, MatchPhrases: []string{strings.Repeat("配额", 129)},
	}).Validate(), "257 Unicode characters should exceed the configured phrase limit")
}
