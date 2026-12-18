package controller

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUserPolicyGroupChangesKeepImplicitSelectionsAuthorized(t *testing.T) {
	previousRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios)) })

	for _, test := range []struct {
		name        string
		payload     string
		wantPrimary string
		wantTopup   string
		wantError   string
	}{
		{name: "user editor removes the old top-up membership", payload: `{"groups":["vip"],"group":"vip","primary_group":"vip"}`, wantPrimary: "vip", wantTopup: "vip"},
		{name: "legacy group replacement uses submitted group and resets omitted selections", payload: `{"group":"vip"}`, wantPrimary: "vip", wantTopup: "vip"},
		{name: "groups-only update resets removed primary", payload: `{"groups":["vip"]}`, wantPrimary: "vip", wantTopup: "vip"},
		{name: "valid independent top-up selection is preserved", payload: `{"groups":["vip","default"],"primary_group":"vip"}`, wantPrimary: "vip", wantTopup: "default"},
		{name: "valid top-up survives normalized group names", payload: `{"groups":[" vip "," default "],"primary_group":"vip"}`, wantPrimary: "vip", wantTopup: "default"},
		{name: "explicit invalid top-up selection falls back to the primary group", payload: `{"groups":["vip"],"primary_group":"vip","topup_group":"default"}`, wantPrimary: "vip", wantTopup: "vip"},
		{name: "explicit invalid primary selection is rejected", payload: `{"groups":["vip"],"primary_group":"default"}`, wantError: "The default group must be one of the selected groups"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var user model.User
			var raw map[string]json.RawMessage
			require.NoError(t, common.UnmarshalJsonStr(test.payload, &user))
			require.NoError(t, common.UnmarshalJsonStr(test.payload, &raw))
			fallback := &model.UserPolicyUpdate{Groups: []string{"default", "vip"}, PrimaryGroup: "default", TopupGroup: "default"}
			update, err := userPolicyFromMutation(user, raw, fallback)
			if test.wantError != "" {
				require.Error(t, err)
				var message *common.Message
				require.ErrorAs(t, err, &message)
				assert.Equal(t, test.wantError, message.Key)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, update)
			assert.Equal(t, test.wantPrimary, update.PrimaryGroup)
			assert.Equal(t, test.wantTopup, update.TopupGroup)
			assert.Equal(t, test.wantPrimary, update.Groups[0])
		})
	}
}

func TestCreateUserPolicyDefaultsToFirstRegisteredGroup(t *testing.T) {
	previousDB := model.DB
	previousRatios := ratio_setting.GroupRatio2JSONString()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = database
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		sqlDB, err := database.DB()
		if err == nil {
			assert.NoError(t, sqlDB.Close())
		}
	})
	require.NoError(t, database.AutoMigrate(&model.Group{}))
	now := common.GetTimestamp()
	require.NoError(t, database.Create(&[]model.Group{
		{Name: "team", Description: "Team", Ratio: 1, SortOrder: 0, CreatedAt: now, UpdatedAt: now},
		{Name: "vip", Description: "VIP", Ratio: 2, SortOrder: 1, CreatedAt: now, UpdatedAt: now},
	}).Error)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"team":1,"vip":2}`))

	raw := map[string]json.RawMessage{"model_limits_enabled": json.RawMessage("false")}
	update, err := userPolicyFromMutation(model.User{}, raw, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"team"}, update.Groups)
	assert.Equal(t, "team", update.PrimaryGroup)
	assert.Equal(t, "team", update.TopupGroup)
}

func TestUserPolicyMutationDistinguishesOmittedNullAndCustomRateLimits(t *testing.T) {
	fallback := &model.UserPolicyUpdate{
		Groups:                []string{"default"},
		PrimaryGroup:          "default",
		TopupGroup:            "default",
		ModelLimits:           []string{},
		ModelBlocklist:        []string{},
		RpmLimit:              common.GetPointer(60),
		ConcurrencyLimit:      common.GetPointer(2),
		StreamTpsLimit:        common.GetPointer(12),
		FirstTokenDelayMs:     common.GetPointer(1000),
		ModelLimitsEnabled:    false,
		ModelBlocklistEnabled: false,
	}
	user := model.User{Group: "default"}
	raw := map[string]json.RawMessage{
		"rpm_limit":            json.RawMessage("90"),
		"concurrency_limit":    json.RawMessage("null"),
		"first_token_delay_ms": json.RawMessage("1500"),
	}

	update, err := userPolicyFromMutation(user, raw, fallback)
	require.NoError(t, err)
	require.NotNil(t, update)
	require.NotNil(t, update.RpmLimit)
	assert.Equal(t, 90, *update.RpmLimit)
	assert.Nil(t, update.ConcurrencyLimit)
	require.NotNil(t, update.StreamTpsLimit)
	assert.Equal(t, 12, *update.StreamTpsLimit, "omitted fields must retain their previous values")
	require.NotNil(t, update.FirstTokenDelayMs)
	assert.Equal(t, 1500, *update.FirstTokenDelayMs)

	audit := userRateLimitAudit(raw, update)
	assert.Equal(t, map[string]interface{}{"mode": userBatchCheckinCustom, "value": 90}, audit["rpm_limit"])
	assert.Equal(t, map[string]interface{}{"mode": userBatchRateLimitClear}, audit["concurrency_limit"])
	assert.NotContains(t, audit, "stream_tps_limit")
	assert.Equal(t, map[string]interface{}{"mode": userBatchCheckinCustom, "value": 1500}, audit["first_token_delay_ms"])
}

func TestValidateUserRateLimitBounds(t *testing.T) {
	assert.NoError(t, validateUserRateLimit(i18n.MsgUserLimitNameRPM, nil))
	assert.NoError(t, validateUserRateLimit(i18n.MsgUserLimitNameRPM, common.GetPointer(1)))
	assert.NoError(t, validateUserRateLimit(i18n.MsgUserLimitNameRPM, common.GetPointer(maxUserRateLimit)))
	assert.Error(t, validateUserRateLimit(i18n.MsgUserLimitNameRPM, common.GetPointer(0)))
	assert.Error(t, validateUserRateLimit(i18n.MsgUserLimitNameRPM, common.GetPointer(-1)))
	assert.Error(t, validateUserRateLimit(i18n.MsgUserLimitNameFirstTokenDelay, common.GetPointer(maxUserRateLimit+1)))
}
