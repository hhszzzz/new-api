package clientpolicy

import (
	hostdto "github.com/QuantumNous/new-api/dto"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func replaceClientPolicySettingForTest(
	t *testing.T,
	value operation_setting.ClientPolicySetting,
) {
	t.Helper()
	setting := operation_setting.GetClientPolicySetting()
	original := *operation_setting.GetClientPolicySettingSnapshot()
	*setting = value
	operation_setting.NormalizeClientPolicySetting()
	t.Cleanup(func() {
		*setting = original
		operation_setting.NormalizeClientPolicySetting()
	})
}

func TestDetectRecognizesBuiltInAndConfiguredClients(t *testing.T) {
	replaceClientPolicySettingForTest(t, operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "desktop_agent",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "path", Mode: "prefix", Value: "/v1/responses"},
					{Source: "header", Header: "X-Client-Request-Id", Mode: "prefix", Value: "desktop-"},
				},
			},
		},
	})

	configured := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	configured.Header.Set("X-Client-Request-Id", "desktop-123")
	assert.Equal(t, "desktop_agent", Detect(configured))
	assert.Equal(t, Identity{Client: "desktop_agent", Rule: "custom:desktop_agent"}, Identify(configured))

	codex := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	codex.Header.Set("User-Agent", "codex_cli_rs/1.2.3")
	assert.Equal(t, ClientCodex, Detect(codex))
	assert.Equal(t, Identity{Client: ClientCodex, Rule: "builtin:codex"}, Identify(codex))

	for _, originator := range []string{
		"codex_cli_rs",
		"codex-tui",
		"codex_vscode",
		"codex_chatgpt_desktop",
		"codex_atlas",
		"Codex Desktop",
	} {
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		request.Header.Set("Originator", originator)
		assert.Equal(t, ClientCodex, Detect(request), originator)
	}

	claude := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	claude.Header.Set("User-Agent", "claude-cli/2.0.0")
	assert.Equal(t, ClientClaudeCode, Detect(claude))

	deepseekHarness := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	deepseekHarness.Header.Set("User-Agent", "deepseek-harness/0.2.1-rc.2 (+https://github.com/deepseek-ai/deepseek-harness)")
	assert.Equal(t, ClientDeepSeekHarness, Detect(deepseekHarness))

	pi := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	pi.Header.Set("User-Agent", "pi (darwin 22.4.0; x64)")
	assert.Equal(t, ClientPi, Detect(pi))

	piPlatform := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	piPlatform.Header.Set("X-Msh-Platform", "pi")
	assert.Equal(t, ClientPi, Detect(piPlatform))

	antigravity := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	antigravity.Header.Set("User-Agent", "Mozilla/5.0 Electron/35.0 Antigravity/1.0")
	assert.Equal(t, ClientAntigravity, Detect(antigravity))

	antigravityMetadata := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	antigravityMetadata.Header.Set("Client-Metadata", `{"ideType": "ANTIGRAVITY", "platform": "linux"}`)
	assert.Equal(t, ClientAntigravity, Detect(antigravityMetadata))

	cline := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cline.Header.Set("X-Title", "Cline")
	assert.Equal(t, ClientCline, Detect(cline))

	openCode := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	openCode.Header.Set("User-Agent", "opencode/1.2.3")
	assert.Equal(t, ClientOpenCode, Detect(openCode))

	kimiCode := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	kimiCode.Header.Set("User-Agent", "kimi-code-cli/0.43.1")
	assert.Equal(t, ClientKimiCode, Detect(kimiCode))

	kimiCodeIdentity := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	kimiCodeIdentity.Header.Set("User-Agent", "kimi-code/0.43.1")
	assert.Equal(t, ClientKimiCode, Detect(kimiCodeIdentity))

	zcode := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	zcode.Header.Set("User-Agent", "ZCode/1.0.0")
	assert.Equal(t, ClientZCode, Detect(zcode))

	zcodeTitle := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	zcodeTitle.Header.Set("X-Title", "ZCode")
	assert.Equal(t, ClientZCode, Detect(zcodeTitle))

	versionedPi := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	versionedPi.Header.Set("User-Agent", "pi/0.80.3 (darwin; node/v22.19.0; arm64)")
	assert.Equal(t, ClientPi, Detect(versionedPi))

	unknown := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	unknown.Header.Set("User-Agent", "curl/8.0")
	assert.Equal(t, ClientUnknown, Detect(unknown))

	retiredGeminiCLI := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	retiredGeminiCLI.Header.Set("User-Agent", "GeminiCLI-acp-zed/0.1.0")
	assert.Equal(t, ClientUnknown, Detect(retiredGeminiCLI))
}

func TestDisplayNameUsesProductNames(t *testing.T) {
	assert.Equal(t, "Codex", DisplayName(ClientCodex))
	assert.Equal(t, "Claude Code", DisplayName(ClientClaudeCode))
	assert.Equal(t, "Pi", DisplayName(ClientPi))
	assert.Equal(t, "DeepSeek Harness", DisplayName(ClientDeepSeekHarness))
	assert.Equal(t, "Antigravity", DisplayName(ClientAntigravity))
	assert.Equal(t, "Cline", DisplayName(ClientCline))
	assert.Equal(t, "OpenCode", DisplayName(ClientOpenCode))
	assert.Equal(t, "Kimi Code", DisplayName(ClientKimiCode))
	assert.Equal(t, "ZCode", DisplayName(ClientZCode))
	assert.Equal(t, "Unknown", DisplayName(ClientUnknown))
	assert.Equal(t, "custom_agent", DisplayName("custom_agent"))
}

func TestIdentifyAntigravityGeminiAPIRequests(t *testing.T) {
	replaceClientPolicySettingForTest(t, operation_setting.ClientPolicySetting{
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			"stable": {Mode: operation_setting.ClientPolicyModeAllow, Clients: []string{ClientAntigravity}},
		},
	})
	for _, test := range []struct {
		name      string
		path      string
		userAgent string
		apiClient string
		want      Identity
	}{
		{
			name: "AGY CLI SDK fingerprint observed in production", path: "/v1beta/models/gemini-4-neon:streamGenerateContent",
			userAgent: "google-genai-sdk/1.79.1 gl-go/go1.28-20261102-RC01 cl/1012564305 +298f53e483 X:fieldtrack,boringcrypto,nogolistexportnewformat",
			want:      Identity{Client: ClientAntigravity, Rule: "builtin:antigravity_sdk"},
		},
		{
			name: "AGY fingerprint in Google API client header", path: "/v1beta/models/gemini-4-neon:streamGenerateContent",
			userAgent: "Go-http-client/1.1",
			apiClient: "google-genai-sdk/1.79.1 gl-go/go1.28-20261102-RC01 cl/1012564305 +298f53e483 X:fieldtrack,boringcrypto,nogolistexportnewformat",
			want:      Identity{Client: ClientAntigravity, Rule: "builtin:antigravity_sdk"},
		},
		{
			name: "SDK versions and Google build identifiers may change", path: "/v1/models/gemini-example:generateContent",
			userAgent: "google-genai-sdk/2.0.0 gl-go/go1.29-20270101-RC01 cl/1012564305 +abc123 X:boringcrypto,nogolistexportnewformat,fieldtrack",
			want:      Identity{Client: ClientAntigravity, Rule: "builtin:antigravity_sdk"},
		},
		{
			name: "ordinary Go GenAI SDK is not AGY", path: "/v1beta/models/gemini-example:streamGenerateContent",
			userAgent: "google-genai-sdk/1.79.1 gl-go/go1.26.1", want: Identity{Client: ClientUnknown},
		},
		{
			name: "ordinary Python GenAI SDK is not AGY", path: "/v1beta/models/gemini-example:generateContent",
			userAgent: "google-genai-sdk/1.79.1 gl-python/3.14.0", want: Identity{Client: ClientUnknown},
		},
		{
			name: "internal build number alone is not AGY", path: "/v1beta/models/gemini-example:generateContent",
			userAgent: "google-genai-sdk/1.79.1 gl-go/go1.28 cl/1012564305", want: Identity{Client: ClientUnknown},
		},
		{
			name: "AGY product user agent remains recognized", path: "/v1beta/models/gemini-example:generateContent",
			userAgent: "antigravity/cli/1.5.15 (aidev_client; os_type=darwin; arch=arm64)", want: Identity{Client: ClientAntigravity, Rule: "builtin:antigravity"},
		},
		{
			name: "AGY CLI enterprise gateway user agent remains recognized", path: "/v1beta/models/gemini-example:streamGenerateContent",
			userAgent: "antigravity/1.2.15 (aidev_client; auth_method=gateway)", want: Identity{Client: ClientAntigravity, Rule: "builtin:antigravity"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, nil)
			request.Header.Set("User-Agent", test.userAgent)
			if test.apiClient != "" {
				request.Header.Set("X-Goog-Api-Client", test.apiClient)
			}
			identity := Identify(request)
			assert.Equal(t, test.want, identity)
			if test.name == "AGY CLI SDK fingerprint observed in production" {
				assert.True(t, IsGroupAllowed("stable", identity.Client))
			}
		})
	}
}

func TestAllowedClientsOnlyDescribesAllowPolicies(t *testing.T) {
	assert.Equal(t,
		[]string{"Claude Code", "DeepSeek Harness"},
		AllowedClients(operation_setting.ClientAccessPolicy{
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{ClientClaudeCode, ClientDeepSeekHarness},
		}),
	)
	assert.Nil(t, AllowedClients(operation_setting.ClientAccessPolicy{
		Mode:    operation_setting.ClientPolicyModeDeny,
		Clients: []string{ClientPi},
	}))
	assert.Nil(t, AllowedClients(operation_setting.ClientAccessPolicy{}))
}

func TestDetectRejectsUnsafeCustomHeaderRules(t *testing.T) {
	replaceClientPolicySettingForTest(t, operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "secret_match",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "header", Header: "Authorization", Mode: "prefix", Value: "Bearer "},
				},
			},
		},
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	request.Header.Set("Authorization", "Bearer secret")
	assert.Equal(t, ClientUnknown, Detect(request))
}

func TestDetectAcceptsValidatedCustomHeaderRules(t *testing.T) {
	replaceClientPolicySettingForTest(t, operation_setting.ClientPolicySetting{
		Rules: []operation_setting.ClientIdentificationRule{
			{
				Name: "desktop_agent",
				Matches: []operation_setting.ClientIdentificationMatch{
					{Source: "header", Header: "X-Desktop-Agent", Mode: "prefix", Value: "demo/"},
				},
			},
		},
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Header.Set("X-Desktop-Agent", "demo/1.2.3")
	assert.Equal(t, "desktop_agent", Detect(request))
}

func TestIsAllowedPreservesUnknownClientSemantics(t *testing.T) {
	allow := operation_setting.ClientAccessPolicy{
		Mode:    operation_setting.ClientPolicyModeAllow,
		Clients: []string{ClientCodex},
	}
	deny := operation_setting.ClientAccessPolicy{
		Mode:    operation_setting.ClientPolicyModeDeny,
		Clients: []string{ClientClaudeCode},
	}

	assert.True(t, IsAllowed(allow, ClientCodex))
	assert.False(t, IsAllowed(allow, ClientUnknown))
	assert.False(t, IsAllowed(deny, ClientClaudeCode))
	assert.True(t, IsAllowed(deny, ClientUnknown))
	assert.True(t, IsAllowed(operation_setting.ClientAccessPolicy{}, ClientUnknown))
	assert.False(t, IsAllowed(operation_setting.ClientAccessPolicy{Mode: "invalid"}, ClientUnknown))
}

func TestIsGroupAllowedUsesConfiguredAllowAndDenyPolicies(t *testing.T) {
	replaceClientPolicySettingForTest(t, operation_setting.ClientPolicySetting{
		GroupPolicies: map[string]operation_setting.ClientAccessPolicy{
			"codex-only": {
				Mode:    operation_setting.ClientPolicyModeAllow,
				Clients: []string{ClientCodex},
			},
			"no-claude": {
				Mode:    operation_setting.ClientPolicyModeDeny,
				Clients: []string{ClientClaudeCode},
			},
		},
	})

	assert.True(t, IsGroupAllowed("codex-only", ClientCodex))
	assert.False(t, IsGroupAllowed("codex-only", ClientUnknown))
	assert.False(t, IsGroupAllowed("no-claude", ClientClaudeCode))
	assert.True(t, IsGroupAllowed("no-claude", ClientUnknown))
	assert.True(t, IsGroupAllowed("unconfigured", ClientUnknown))
}

func TestChannelPolicyIsReadFromTypedChannelSettings(t *testing.T) {
	settings := hostdto.ChannelOtherSettings{
		ClientPolicy: operation_setting.ClientAccessPolicy{
			Mode:    operation_setting.ClientPolicyModeAllow,
			Clients: []string{ClientCodex},
		},
	}
	encoded, err := common.Marshal(settings)
	require.NoError(t, err)
	channel := &model.Channel{OtherSettings: string(encoded)}

	assert.True(t, IsChannelAllowed(channel, ClientCodex))
	assert.False(t, IsChannelAllowed(channel, ClientClaudeCode))
}
