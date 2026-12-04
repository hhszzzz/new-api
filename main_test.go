package main

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestContentModerationMigrationErrorStopsStartup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	instances := `[{"id":"rp_group","name":"Group Mod","plugin":"content-moderation","enabled":true,"global":false,"groups":["vip"],"models":[],"config":{"url":"https://api.openai.com/v1/moderations"}}]`
	require.NoError(t, db.Create(&[]model.Option{
		{Key: request_plugin_setting.InstancesOption, Value: instances},
		{Key: "prompt_audit.mode", Value: prompt_audit_setting.ModeBlocking},
		{Key: "prompt_audit.all_groups", Value: "true"},
	}).Error)

	err = migrateContentModerationAtStartup()
	require.ErrorContains(t, err, "failed to migrate content moderation")

	var saved model.Option
	require.NoError(t, db.Where(&model.Option{Key: request_plugin_setting.InstancesOption}).First(&saved).Error)
	require.Equal(t, instances, saved.Value, "startup must not proceed after an unrepresentable moderation scope")
}
