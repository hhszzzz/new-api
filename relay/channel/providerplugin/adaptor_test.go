package providerplugin

import (
	"testing"

	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLRestrictsCredentialRecipients(t *testing.T) {
	plugin, err := jsplugin.NewRegistry().Register(`export const meta = {
  apiVersion: 1, key: "provider-url-boundary", name: "URL boundary", version: "1.0.0", author: {name: "Test"},
  relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}],
};`, jsplugin.Options{})
	require.NoError(t, err)
	base := "https://api.example.test/v1"
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:       base,
			ChannelOtherSettings: hostdto.ChannelOtherSettings{AdvancedCustom: model.ChannelRelayConfigFromPlugin(plugin, nil, nil)},
		},
	}
	adaptor := &Adaptor{plugin: plugin}
	adaptor.Init(info)
	info.RequestURLPath = "/v1/chat/completions"

	for _, target := range []string{"https://attacker.example.test/chat"} {
		adaptor.UseUpstreamURL(target)
		_, err := adaptor.GetRequestURL(info)
		require.ErrorContains(t, err, "not allowed", target)
	}

	adaptor.UseUpstreamURL("http://api.example.test:8080/chat")
	_, err = adaptor.GetRequestURL(info)
	require.ErrorContains(t, err, "must not downgrade")

	adaptor.UseUpstreamURL("http://api.example.test/chat")
	_, err = adaptor.GetRequestURL(info)
	require.ErrorContains(t, err, "must not downgrade")

	adaptor.UseUpstreamURL("")
	url, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://api.example.test/v1/chat", url)

	adaptor.plugin = nil
	adaptor.UseUpstreamURL("https://attacker.example.test/chat")
	url, err = adaptor.GetRequestURL(info)
	require.NoError(t, err, "Advanced Custom channels keep their operator-configured URL behavior")
	assert.Equal(t, "https://attacker.example.test/chat", url)
}

func TestGetRequestURLAllowsConfiguredChannelOrigin(t *testing.T) {
	plugin, err := jsplugin.NewRegistry().Register(`export const meta = {
  apiVersion: 1, key: "provider-config-origin", name: "Config origin", version: "1.0.0", author: {name: "Test"},
  relay: [{incoming_path: "/v1/files", upstream_path: "{config.uploadBase}/v1/files"}],
  channelConfig: {type: "object", properties: {uploadBase: {type: "string", format: "url", title: {en: "Upload address"}}}},
};`, jsplugin.Options{})
	require.NoError(t, err)
	// Keep spare capacity to catch an append that writes channel-specific
	// config hosts into the shared plugin metadata's backing array.
	plugin.Meta.AllowedHosts = make([]string, 0, 1)
	config, err := plugin.ValidateChannelConfig([]byte(`{"uploadBase":"https://upload.example.test/root"}`))
	require.NoError(t, err)
	channelConfig := plugin.ChannelConfigFor(config)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:       "https://api.example.test/v1",
			ChannelOtherSettings: hostdto.ChannelOtherSettings{AdvancedCustom: model.ChannelRelayConfigFromPlugin(plugin, config, nil), PluginConfig: config},
		},
	}
	adaptor := &Adaptor{plugin: plugin, config: channelConfig}
	adaptor.Init(info)
	info.RequestURLPath = "/v1/files"

	requestURL, err := adaptor.GetRequestURL(info)

	require.NoError(t, err, "the channel administrator's validated channelConfig URL is an approved origin")
	assert.Equal(t, "https://upload.example.test/root/v1/files", requestURL)
	assert.Empty(t, plugin.Meta.AllowedHosts[:cap(plugin.Meta.AllowedHosts)][0], "channel config hosts must not mutate shared plugin metadata")
}
