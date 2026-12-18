package request_plugin_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigUpdatePublishesDetachedInstanceSnapshot(t *testing.T) {
	previous, err := common.Marshal(requestPluginSetting.Instances)
	require.NoError(t, err)
	t.Cleanup(func() {
		handled, restoreErr := config.GlobalConfig.Update("request_plugin_setting", map[string]string{
			"instances": string(previous),
		})
		require.NoError(t, restoreErr)
		assert.True(t, handled)
	})

	handled, err := config.GlobalConfig.Update("request_plugin_setting", map[string]string{
		"instances": `[{"id":"rp_test","name":"Test","plugin":"test","enabled":true,"groups":["vip"],"models":["model-a"],"config":{"key":"original"}}]`,
	})
	require.NoError(t, err)
	assert.True(t, handled)

	requestPluginSetting.Instances[0].Groups[0] = "changed"
	requestPluginSetting.Instances[0].Models[0] = "changed"
	requestPluginSetting.Instances[0].Config[8] = 'x'

	instances := GetInstances()
	require.Len(t, instances, 1)
	assert.Equal(t, []string{"vip"}, instances[0].Groups)
	assert.Equal(t, []string{"model-a"}, instances[0].Models)
	assert.JSONEq(t, `{"key":"original"}`, string(instances[0].Config))
}

func TestPluginMigrationMarkerKeepsLegacyPolicyUnderPluginLifecycle(t *testing.T) {
	previousInstances, err := common.Marshal(requestPluginSetting.Instances)
	require.NoError(t, err)
	previousMigrated, err := common.Marshal(requestPluginSetting.NativeMigrated)
	require.NoError(t, err)
	t.Cleanup(func() {
		handled, restoreErr := config.GlobalConfig.Update("request_plugin_setting", map[string]string{
			"instances":       string(previousInstances),
			"native_migrated": string(previousMigrated),
		})
		require.NoError(t, restoreErr)
		assert.True(t, handled)
	})

	handled, err := config.GlobalConfig.Update("request_plugin_setting", map[string]string{
		"instances":       `[]`,
		"native_migrated": `["prompt-audit"]`,
	})
	require.NoError(t, err)
	assert.True(t, handled)

	assert.True(t, IsPluginManaged("prompt-audit"), "deleting a migrated instance must not reactivate the legacy always-on path")
	assert.False(t, IsPluginManaged("prompt-wordlists"))
}
