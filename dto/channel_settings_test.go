package dto

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelAdmissionControlDefaultsValidationAndRoundTrip(t *testing.T) {
	defaults := (ChannelAdmissionControl{}).Normalized()
	assert.Equal(t, 30_000, defaults.WaitTimeoutMs)
	assert.Equal(t, 5_000, defaults.HeartbeatIntervalMs)
	assert.Equal(t, 20, defaults.MaxWaitingTotal)
	assert.Equal(t, 5, defaults.MaxWaitingPerUser)
	assert.Equal(t, ChannelAdmissionSoupModeInterval, defaults.SoupMode)
	require.NotNil(t, defaults.SoupAfterMs)
	assert.Equal(t, 30_000, *defaults.SoupAfterMs)
	assert.Equal(t, 15_000, defaults.SoupIntervalMs)
	assert.Equal(t, 20, defaults.SoupRatioPercent)
	require.NoError(t, defaults.Validate())

	soupAfterMs := 0
	explicitZero := ChannelAdmissionControl{SoupAfterMs: &soupAfterMs}.Normalized()
	require.NotNil(t, explicitZero.SoupAfterMs)
	assert.Zero(t, *explicitZero.SoupAfterMs)
	require.NoError(t, explicitZero.Validate())

	settings := ChannelOtherSettings{AdmissionControl: &ChannelAdmissionControl{SoupMode: ChannelAdmissionSoupModeRatio}}
	encoded, err := json.Marshal(settings)
	require.NoError(t, err)
	var decoded ChannelOtherSettings
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.NotNil(t, decoded.AdmissionControl)
	assert.Equal(t, ChannelAdmissionSoupModeRatio, decoded.AdmissionControl.SoupMode)
	assert.Equal(t, 20, decoded.AdmissionControl.Normalized().SoupRatioPercent)

	invalid := &ChannelAdmissionControl{MaxWaitingTotal: 2, MaxWaitingPerUser: 3}
	assert.ErrorContains(t, invalid.Validate(), "max_waiting_per_user")
}

func TestChannelModelConcurrencyLimitsValidation(t *testing.T) {
	settings := ChannelOtherSettings{ModelConcurrencyLimits: []ChannelModelConcurrencyLimit{
		{ModelName: "gpt-4.1", ConcurrencyLimit: 2},
	}}
	assert.NoError(t, settings.ValidateModelConcurrencyLimits())

	settings.ModelConcurrencyLimits = []ChannelModelConcurrencyLimit{
		{ModelName: "gpt-4.1", ConcurrencyLimit: 1},
		{ModelName: "gpt-4.1", ConcurrencyLimit: 2},
	}
	assert.ErrorContains(t, settings.ValidateModelConcurrencyLimits(), "duplicate model_name")

	settings.ModelConcurrencyLimits = []ChannelModelConcurrencyLimit{{ModelName: "gpt-4.1"}}
	assert.ErrorContains(t, settings.ValidateModelConcurrencyLimits(), "concurrency_limit")

	settings.ModelConcurrencyLimits = make([]ChannelModelConcurrencyLimit, 500)
	for i := range settings.ModelConcurrencyLimits {
		settings.ModelConcurrencyLimits[i] = ChannelModelConcurrencyLimit{ModelName: fmt.Sprintf("model-%d", i), ConcurrencyLimit: 1}
	}
	assert.NoError(t, settings.ValidateModelConcurrencyLimits())
	settings.ModelConcurrencyLimits = append(settings.ModelConcurrencyLimits, ChannelModelConcurrencyLimit{ModelName: "model-500", ConcurrencyLimit: 1})
	assert.ErrorContains(t, settings.ValidateModelConcurrencyLimits(), "at most 500")
}

func TestProtocolCapabilitiesValidate(t *testing.T) {
	allow := true
	valid := &ProtocolCapabilities{
		UpstreamProtocols: []string{ProtocolCapabilityChat, ProtocolCapabilityResponses, ProtocolCapabilityGemini},
		AllowConversion:   &allow,
		ModelOverrides: []ProtocolCapabilityModelOverride{
			{
				ModelPattern:      `^gpt-5`,
				UpstreamProtocols: []string{ProtocolCapabilityResponses},
			},
		},
	}
	require.NoError(t, valid.Validate())
	require.NoError(t, (&ProtocolCapabilities{SelectionMode: ProtocolSelectionModeAuto}).Validate())
	assert.Equal(t, ProtocolSelectionModeStrict, (&ProtocolCapabilities{}).GetSelectionMode())

	tests := []struct {
		name         string
		capabilities *ProtocolCapabilities
		want         string
	}{
		{
			name:         "empty protocols",
			capabilities: &ProtocolCapabilities{},
			want:         "must not be empty",
		},
		{
			name: "unknown selection mode",
			capabilities: &ProtocolCapabilities{
				SelectionMode:     "probe",
				UpstreamProtocols: []string{ProtocolCapabilityChat},
			},
			want: "selection_mode",
		},
		{
			name: "unknown protocol",
			capabilities: &ProtocolCapabilities{
				UpstreamProtocols: []string{"completions"},
			},
			want: "unsupported protocol",
		},
		{
			name: "duplicate protocol",
			capabilities: &ProtocolCapabilities{
				UpstreamProtocols: []string{ProtocolCapabilityChat, ProtocolCapabilityChat},
			},
			want: "duplicate protocol",
		},
		{
			name: "missing override pattern",
			capabilities: &ProtocolCapabilities{
				UpstreamProtocols: []string{ProtocolCapabilityChat},
				ModelOverrides:    []ProtocolCapabilityModelOverride{{}},
			},
			want: "model_pattern is required",
		},
		{
			name: "invalid override regex",
			capabilities: &ProtocolCapabilities{
				UpstreamProtocols: []string{ProtocolCapabilityChat},
				ModelOverrides:    []ProtocolCapabilityModelOverride{{ModelPattern: "["}},
			},
			want: "model_pattern is invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.capabilities.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want)
		})
	}
}

func TestProtocolCapabilitiesResolveUsesFirstMatchingOverride(t *testing.T) {
	allow := true
	disallow := false
	capabilities := &ProtocolCapabilities{
		UpstreamProtocols: []string{ProtocolCapabilityChat},
		AllowConversion:   &disallow,
		ModelOverrides: []ProtocolCapabilityModelOverride{
			{
				ModelPattern:      `^provider-model$`,
				UpstreamProtocols: []string{ProtocolCapabilityResponses},
				AllowConversion:   &allow,
			},
			{
				ModelPattern:      `provider-.*`,
				UpstreamProtocols: []string{ProtocolCapabilityMessages},
			},
		},
	}

	protocols, conversion := capabilities.Resolve("provider-model")

	assert.Equal(t, []string{ProtocolCapabilityResponses}, protocols)
	require.NotNil(t, conversion)
	assert.True(t, *conversion)
}

func TestAdvancedCustomValidateResponsesToChatConverterPath(t *testing.T) {
	valid := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
			},
		},
	}
	require.NoError(t, valid.Validate())

	validGemini := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
			},
		},
	}
	require.NoError(t, validGemini.Validate())

	validClaude := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/messages",
				Converter:    advancedCustomConverterOpenAIResponsesToClaudeMessages,
			},
		},
	}
	require.NoError(t, validClaude.Validate())
	assert.Equal(t, []types.EndpointType{types.EndpointTypeOpenAIResponse}, validClaude.SupportedEndpointTypesForModel("claude-test"))

	tests := []struct {
		name         string
		incomingPath string
	}{
		{name: "chat completions", incomingPath: "/v1/chat/completions"},
		{name: "responses compact", incomingPath: "/v1/responses/compact"},
		{name: "messages", incomingPath: "/v1/messages"},
	}

	for _, converter := range []string{advancedCustomConverterOpenAIResponsesToOpenAIChat, advancedCustomConverterOpenAIResponsesToClaudeMessages} {
		for _, tt := range tests {
			t.Run(converter+"/"+tt.name, func(t *testing.T) {
				config := &AdvancedCustomConfig{
					Routes: []AdvancedCustomRoute{
						{
							IncomingPath: tt.incomingPath,
							UpstreamPath: "/v1/chat/completions",
							Converter:    converter,
						},
					},
				}
				err := config.Validate()
				require.ErrorContains(t, err, "converter does not match incoming_path")
			})
		}
	}
}

func TestAdvancedCustomValidateMessagesResponsesConverters(t *testing.T) {
	tests := []struct {
		name         string
		incomingPath string
		upstreamPath string
		converter    string
	}{
		{
			name:         "Messages to Responses",
			incomingPath: "/v1/messages",
			upstreamPath: "/v1/responses",
			converter:    advancedCustomConverterClaudeMessagesToResponses,
		},
		{
			name:         "Responses to Messages",
			incomingPath: "/v1/responses",
			upstreamPath: "/v1/messages",
			converter:    advancedCustomConverterOpenAIResponsesToClaude,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := &AdvancedCustomConfig{Routes: []AdvancedCustomRoute{{
				IncomingPath: test.incomingPath,
				UpstreamPath: test.upstreamPath,
				Converter:    test.converter,
			}}}
			require.NoError(t, config.Validate())
		})
	}
}

func TestAdvancedCustomValidateModelListRouteConstraints(t *testing.T) {
	valid := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: AdvancedCustomModelListPath,
				UpstreamPath: "https://upstream.example/custom/models",
				Converter:    advancedCustomConverterNone,
			},
		},
	}
	require.NoError(t, valid.Validate())

	tests := []struct {
		name   string
		routes []AdvancedCustomRoute
		want   string
	}{
		{
			name: "model matching rules",
			routes: []AdvancedCustomRoute{
				{
					IncomingPath: AdvancedCustomModelListPath,
					UpstreamPath: "/v1/models",
					Models:       []string{"gpt-4o"},
				},
			},
			want: "models must be empty",
		},
		{
			name: "converter",
			routes: []AdvancedCustomRoute{
				{
					IncomingPath: AdvancedCustomModelListPath,
					UpstreamPath: "/v1/models",
					Converter:    advancedCustomConverterOpenAIChatToOpenAIResponses,
				},
			},
			want: "converter must be none",
		},
		{
			name: "model placeholder",
			routes: []AdvancedCustomRoute{
				{
					IncomingPath: AdvancedCustomModelListPath,
					UpstreamPath: "/v1/models/{model}",
				},
			},
			want: "upstream_path must not contain {model}",
		},
		{
			name: "duplicate routes",
			routes: []AdvancedCustomRoute{
				{IncomingPath: AdvancedCustomModelListPath, UpstreamPath: "/v1/models"},
				{IncomingPath: AdvancedCustomModelListPath, UpstreamPath: "/provider/models"},
			},
			want: "duplicates the /v1/models route",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&AdvancedCustomConfig{Routes: tt.routes}).Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestAdvancedCustomModelListRouteRequiresExactIncomingPath(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/{model}",
				UpstreamPath: "/generic/{model}",
			},
			{
				IncomingPath: AdvancedCustomModelListPath,
				UpstreamPath: "/provider/models",
			},
		},
	}
	require.NoError(t, config.Validate())

	route, ok := config.ModelListRoute()
	require.True(t, ok)
	assert.Equal(t, "/provider/models", route.UpstreamPath)
}

func TestAdvancedCustomValidateBalanceRouteConstraints(t *testing.T) {
	valid := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{{
			IncomingPath: AdvancedCustomBalancePath,
			UpstreamPath: "/provider/balance",
			Converter:    advancedCustomConverterNone,
		}},
	}
	require.NoError(t, valid.Validate())

	route, ok := valid.BalanceRoute()
	require.True(t, ok)
	assert.Equal(t, "/provider/balance", route.UpstreamPath)

	tests := []struct {
		name   string
		routes []AdvancedCustomRoute
		want   string
	}{
		{
			name: "model matching rules",
			routes: []AdvancedCustomRoute{{
				IncomingPath: AdvancedCustomBalancePath,
				UpstreamPath: "/provider/balance",
				Models:       []string{"gpt-4o"},
			}},
			want: "models must be empty",
		},
		{
			name: "converter",
			routes: []AdvancedCustomRoute{{
				IncomingPath: AdvancedCustomBalancePath,
				UpstreamPath: "/provider/balance",
				Converter:    advancedCustomConverterOpenAIChatToOpenAIResponses,
			}},
			want: "converter must be none",
		},
		{
			name: "model placeholder",
			routes: []AdvancedCustomRoute{{
				IncomingPath: AdvancedCustomBalancePath,
				UpstreamPath: "/provider/{model}/balance",
			}},
			want: "upstream_path must not contain {model}",
		},
		{
			name: "duplicate routes",
			routes: []AdvancedCustomRoute{
				{IncomingPath: AdvancedCustomBalancePath, UpstreamPath: "/provider/balance"},
				{IncomingPath: AdvancedCustomBalancePath, UpstreamPath: "/provider/credits"},
			},
			want: "duplicates the /v1/dashboard/billing/credit_grants route",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&AdvancedCustomConfig{Routes: tt.routes}).Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestAdvancedCustomValidateDuplicateIncomingPathWithDisjointModels(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"gpt-4o"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"gemini-2.5-flash"},
			},
		},
	}

	require.NoError(t, config.Validate())
}

func TestAdvancedCustomValidateDuplicateIncomingPathRejectsOverlappingModels(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"shared-model"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"shared-model"},
			},
		},
	}

	err := config.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "models overlaps")
}

func TestAdvancedCustomValidateDuplicateIncomingPathRejectsMultipleCatchAllRoutes(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
			},
		},
	}

	err := config.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "catch-all already exists")
}

func TestAdvancedCustomValidateDuplicateIncomingPathRequiresCatchAllLast(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"gemini-2.5-flash"},
			},
		},
	}

	err := config.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "catch-all route must be last")
}

func TestAdvancedCustomMatchPathForModel(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"gemini-2.5-flash"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"gpt-4o"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/responses",
				Converter:    advancedCustomConverterNone,
			},
		},
	}
	require.NoError(t, config.Validate())

	geminiRoute, ok := config.MatchPathForModel("/v1/responses", "gemini-2.5-flash")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterOpenAIResponsesToGemini, geminiRoute.Converter)

	chatRoute, ok := config.MatchPathForModel("/v1/responses", "gpt-4o")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterOpenAIResponsesToOpenAIChat, chatRoute.Converter)

	fallbackRoute, ok := config.MatchPathForModel("/v1/responses", "unknown-model")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterNone, fallbackRoute.Converter)
}

func TestAdvancedCustomMatchPathForModelRegexRules(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"re:(?i)^OAI-"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/responses",
				Converter:    advancedCustomConverterNone,
			},
		},
	}
	require.NoError(t, config.Validate())

	geminiRoute, ok := config.MatchPathForModel("/v1/responses", "gemini-2.5-flash")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterOpenAIResponsesToGemini, geminiRoute.Converter)

	chatRoute, ok := config.MatchPathForModel("/v1/responses", "oai-test")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterOpenAIResponsesToOpenAIChat, chatRoute.Converter)

	fallbackRoute, ok := config.MatchPathForModel("/v1/responses", "gpt-4o")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterNone, fallbackRoute.Converter)
}

func TestAdvancedCustomRouteModelRegexRulesAreCachedCompiled(t *testing.T) {
	require.True(t, matchAdvancedCustomRouteModelRule("re:^cache-probe-", "cache-probe-model"))

	cached, ok := advancedCustomModelRegexCache.Load("^cache-probe-")
	require.True(t, ok)
	require.NotNil(t, cached)
	require.IsType(t, &regexp.Regexp{}, cached)

	// Invalid patterns never match and are cached as nil so they are not recompiled.
	require.False(t, matchAdvancedCustomRouteModelRule("re:(", "anything"))
	cached, ok = advancedCustomModelRegexCache.Load("(")
	require.True(t, ok)
	require.Nil(t, cached)

	// Cached entries keep matching correctly on subsequent calls.
	require.True(t, matchAdvancedCustomRouteModelRule("re:^cache-probe-", "cache-probe-other"))
	require.False(t, matchAdvancedCustomRouteModelRule("re:^cache-probe-", "other-model"))
}

func TestAdvancedCustomRouteAcceptsUnnormalizedModelRules(t *testing.T) {
	route := AdvancedCustomRoute{Models: []string{" ", "re:(", " re:^gpt- ", " exact "}}
	assert.True(t, route.AcceptsModel(" gpt-4o "))
	assert.True(t, route.AcceptsModel("exact"))
	assert.False(t, route.AcceptsModel("other-model"))
	assert.False(t, route.AcceptsModel("re:("))
	assert.True(t, (AdvancedCustomRoute{Models: []string{" "}}).AcceptsModel("other-model"))
}

func TestAdvancedCustomMatchPathForModelExactRuleDoesNotMatchPrefix(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"gemini"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/responses",
				Converter:    advancedCustomConverterNone,
			},
		},
	}
	require.NoError(t, config.Validate())

	fallbackRoute, ok := config.MatchPathForModel("/v1/responses", "gemini-2.5-flash")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterNone, fallbackRoute.Converter)
}

func TestAdvancedCustomValidateDuplicateIncomingPathRejectsInvalidRegexModels(t *testing.T) {
	tests := []struct {
		name   string
		models []string
		want   string
	}{
		{name: "empty regex", models: []string{"re:"}, want: "regex is empty"},
		{name: "invalid regex", models: []string{"re:["}, want: "regex is invalid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &AdvancedCustomConfig{
				Routes: []AdvancedCustomRoute{
					{
						IncomingPath: "/v1/responses",
						UpstreamPath: "/v1beta/models/{model}:generateContent",
						Converter:    advancedCustomConverterOpenAIResponsesToGemini,
						Models:       tt.models,
					},
				},
			}

			err := config.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestAdvancedCustomValidateDuplicateIncomingPathRejectsDuplicateRegexModels(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"re:^gemini-"},
			},
		},
	}

	err := config.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "models overlaps")
}

func TestAdvancedCustomMatchPathForModelUsesFirstMatchingRegexRoute(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterOpenAIResponsesToOpenAIChat,
				Models:       []string{"gemini-2.5-flash"},
			},
		},
	}
	require.NoError(t, config.Validate())

	route, ok := config.MatchPathForModel("/v1/responses", "gemini-2.5-flash")
	require.True(t, ok)
	assert.Equal(t, advancedCustomConverterOpenAIResponsesToGemini, route.Converter)
}

func TestAdvancedCustomSupportedEndpointTypesForModel(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/responses",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Converter:    advancedCustomConverterOpenAIResponsesToGemini,
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1beta/models/{model}:generateContent",
				UpstreamPath: "/v1beta/models/{model}:generateContent",
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1beta/models/{model}:streamGenerateContent",
				UpstreamPath: "/v1beta/models/{model}:streamGenerateContent",
				Models:       []string{"re:^gemini-"},
			},
			{
				IncomingPath: "/v1/chat/completions",
				UpstreamPath: "/v1/chat/completions",
				Models:       []string{"gpt-4o"},
			},
			{
				IncomingPath: "/v1/messages",
				UpstreamPath: "/v1/messages",
			},
			{
				IncomingPath: "/custom/endpoint",
				UpstreamPath: "/custom/endpoint",
			},
		},
	}
	require.NoError(t, config.Validate())

	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAIResponse,
		types.EndpointTypeGemini,
		types.EndpointTypeAnthropic,
	}, config.SupportedEndpointTypesForModel("gemini-2.5-flash"))
	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAI,
		types.EndpointTypeAnthropic,
	}, config.SupportedEndpointTypesForModel("gpt-4o"))
	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeAnthropic,
	}, config.SupportedEndpointTypesForModel("other-model"))
}

func TestAdvancedCustomValidateAlphaSearchConverterPath(t *testing.T) {
	valid := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/alpha/search",
				UpstreamPath: "/v1/alpha/search",
				Converter:    advancedCustomConverterNone,
			},
		},
	}
	require.NoError(t, valid.Validate())
	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAIAlphaSearch,
	}, valid.SupportedEndpointTypesForModel("gpt-5.1"))

	nonNoneConverters := []string{
		advancedCustomConverterClaudeMessagesToOpenAIChat,
		advancedCustomConverterClaudeMessagesToResponses,
		advancedCustomConverterOpenAIChatToClaudeMessages,
		advancedCustomConverterOpenAIChatToOpenAIResponses,
		advancedCustomConverterOpenAIResponsesToOpenAIChat,
		advancedCustomConverterOpenAIResponsesToClaude,
		advancedCustomConverterOpenAIResponsesToGemini,
		advancedCustomConverterOpenAIResponsesToClaudeMessages,
		advancedCustomConverterGeminiContentToOpenAIChat,
		advancedCustomConverterOpenAIChatToGeminiContent,
	}
	for _, converter := range nonNoneConverters {
		t.Run(converter, func(t *testing.T) {
			config := &AdvancedCustomConfig{
				Routes: []AdvancedCustomRoute{
					{
						IncomingPath: "/v1/alpha/search",
						UpstreamPath: "/v1/alpha/search",
						Converter:    converter,
					},
				},
			}
			err := config.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "converter does not match incoming_path")
		})
	}
}

func TestAdvancedCustomValidateRoutePassThroughBody(t *testing.T) {
	valid := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath:           "/v1/chat/completions",
				UpstreamPath:           "/v1/chat/completions",
				PassThroughBodyEnabled: true,
			},
			{
				IncomingPath:           "/v1/rerank",
				UpstreamPath:           "/v1/rerank",
				Converter:              AdvancedCustomConverterSGLangRerank,
				PassThroughBodyEnabled: true,
			},
			{
				IncomingPath: "/v1/messages",
				UpstreamPath: "/v1/chat/completions",
				Converter:    advancedCustomConverterClaudeMessagesToOpenAIChat,
			},
		},
	}
	require.NoError(t, valid.Validate())

	route, ok := valid.MatchPathForModel("/v1/chat/completions", "gpt-4o")
	require.True(t, ok)
	assert.True(t, route.PassThroughBodyEnabled)
	route, ok = valid.MatchPathForModel("/v1/messages", "gpt-4o")
	require.True(t, ok)
	assert.False(t, route.PassThroughBodyEnabled)

	encoded, err := json.Marshal(valid.Routes[2])
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "pass_through_body_enabled")

	tests := []struct {
		name  string
		route AdvancedCustomRoute
		want  string
	}{
		{
			name: "converter route",
			route: AdvancedCustomRoute{
				IncomingPath:           "/v1/messages",
				UpstreamPath:           "/v1/chat/completions",
				Converter:              advancedCustomConverterClaudeMessagesToOpenAIChat,
				PassThroughBodyEnabled: true,
			},
			want: "pass_through_body_enabled requires converter none",
		},
		{
			name: "model list route",
			route: AdvancedCustomRoute{
				IncomingPath:           AdvancedCustomModelListPath,
				UpstreamPath:           "/v1/models",
				PassThroughBodyEnabled: true,
			},
			want: "pass_through_body_enabled must be false for /v1/models",
		},
		{
			name: "balance route",
			route: AdvancedCustomRoute{
				IncomingPath:           AdvancedCustomBalancePath,
				UpstreamPath:           "/provider/balance",
				PassThroughBodyEnabled: true,
			},
			want: "pass_through_body_enabled must be false for /v1/dashboard/billing/credit_grants",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&AdvancedCustomConfig{Routes: []AdvancedCustomRoute{tt.route}}).Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestChannelSettingsHTTPTransportJSONRoundTrip(t *testing.T) {
	legacy := `{"proxy":"http://127.0.0.1:8080","force_format":true}`
	var settings ChannelSettings
	require.NoError(t, json.Unmarshal([]byte(legacy), &settings))
	assert.Equal(t, "http://127.0.0.1:8080", settings.Proxy)
	assert.True(t, settings.ForceFormat)
	assert.Empty(t, settings.HTTPProtocol)
	assert.Zero(t, settings.HTTP2ConnectionShards)

	encoded, err := json.Marshal(settings)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "http_protocol")
	assert.NotContains(t, string(encoded), "http2_connection_shards")
	assert.NotContains(t, string(encoded), "tls_insecure_skip_verify")

	explicit := ChannelSettings{
		Proxy:                 "socks5://127.0.0.1:1080",
		HTTPProtocol:          HTTPProtocolHTTP1,
		HTTP2ConnectionShards: 1,
		TLSInsecureSkipVerify: true,
	}
	encoded, err = json.Marshal(explicit)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"http_protocol":"http1"`)
	assert.Contains(t, string(encoded), `"tls_insecure_skip_verify":true`)

	var decoded ChannelSettings
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, explicit.HTTPProtocol, decoded.HTTPProtocol)
	assert.Equal(t, 1, decoded.HTTP2ConnectionShards)
	assert.True(t, decoded.TLSInsecureSkipVerify)

	sharded := ChannelSettings{HTTP2ConnectionShards: 4}
	encoded, err = json.Marshal(sharded)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"http2_connection_shards":4`)
	assert.NotContains(t, string(encoded), "http_protocol")
}

func TestChannelSettingsValidateHTTPTransport(t *testing.T) {
	require.NoError(t, (&ChannelSettings{}).ValidateHTTPTransport())
	require.NoError(t, (&ChannelSettings{HTTPProtocol: "AUTO"}).ValidateHTTPTransport())
	require.NoError(t, (&ChannelSettings{HTTPProtocol: "http1"}).ValidateHTTPTransport())
	require.NoError(t, (&ChannelSettings{HTTP2ConnectionShards: 8}).ValidateHTTPTransport())

	err := (&ChannelSettings{HTTPProtocol: "http2"}).ValidateHTTPTransport()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http_protocol")

	err = (&ChannelSettings{HTTP2ConnectionShards: -1}).ValidateHTTPTransport()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http2_connection_shards")

	err = (&ChannelSettings{HTTP2ConnectionShards: 9}).ValidateHTTPTransport()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http2_connection_shards")

	err = (&ChannelSettings{HTTPProtocol: "http1", HTTP2ConnectionShards: 2}).ValidateHTTPTransport()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http2_connection_shards")
}

func TestChannelOtherSettingsValidateToolLossPolicy(t *testing.T) {
	require.NoError(t, (*ChannelOtherSettings)(nil).ValidateToolLossPolicy())
	require.NoError(t, (&ChannelOtherSettings{}).ValidateToolLossPolicy())
	require.NoError(t, (&ChannelOtherSettings{ToolLossPolicy: "allow"}).ValidateToolLossPolicy())
	require.NoError(t, (&ChannelOtherSettings{ToolLossPolicy: "safe"}).ValidateToolLossPolicy())
	require.NoError(t, (&ChannelOtherSettings{ToolLossPolicy: "strict"}).ValidateToolLossPolicy())

	err := (&ChannelOtherSettings{ToolLossPolicy: "drop"}).ValidateToolLossPolicy()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tool_loss_policy")
}

func TestChannelOtherSettingsResolveContextLimit(t *testing.T) {
	require.NoError(t, (*ChannelOtherSettings)(nil).ValidateContextLimits())
	require.NoError(t, (&ChannelOtherSettings{}).ValidateContextLimits())
	require.NoError(t, (&ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{
		{ModelPattern: `^kimi-`, ContextLimit: 262144},
		{ModelPattern: `^kimi-k3$`, ContextLimit: 1000000},
	}}).ValidateContextLimits())

	settings := &ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{
		{ModelPattern: `^kimi-`, ContextLimit: 262144},
		{ModelPattern: `^kimi-k3$`, ContextLimit: 1000000},
	}}
	limit, ok := settings.ResolveContextLimit("kimi-k2")
	require.True(t, ok)
	assert.Equal(t, 262144, limit)

	// First matching rule wins even when a later rule is more specific.
	limit, ok = settings.ResolveContextLimit("kimi-k3")
	require.True(t, ok)
	assert.Equal(t, 262144, limit)

	_, ok = settings.ResolveContextLimit("gpt-5")
	assert.False(t, ok)

	_, ok = (*ChannelOtherSettings)(nil).ResolveContextLimit("kimi-k3")
	assert.False(t, ok)

	err := (&ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{{ContextLimit: 1}}}).ValidateContextLimits()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "model_pattern is required")

	err = (&ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{{ModelPattern: "(", ContextLimit: 1}}}).ValidateContextLimits()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "model_pattern is invalid")

	err = (&ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{{ModelPattern: "^a$", ContextLimit: 0}}}).ValidateContextLimits()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "context_limit must be between")

	err = (&ChannelOtherSettings{ContextLimits: []ChannelContextLimitRule{{ModelPattern: "^a$", ContextLimit: 100000001}}}).ValidateContextLimits()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "context_limit must be between")
}
