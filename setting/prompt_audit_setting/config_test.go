package prompt_audit_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptAuditProbeDefaultsAndScopeInheritance(t *testing.T) {
	old := GetSetting()
	t.Cleanup(func() { old.PublishConfig() })
	configured := validSetting()
	require.NoError(t, configured.ValidateConfig())
	assert.Contains(t, configured.ProbePhrases, "你好")
	configured.ProbePhrases = []string{}
	configured.PublishConfig()
	assert.NotNil(t, GetSetting().ProbePhrases)
	assert.Empty(t, GetSetting().ProbePhrases)
	configured.ProbePhrases = []string{"custom"}
	configured.PublishConfig()
	configured = validSetting()
	require.NoError(t, configured.ValidateConfig())
	assert.Contains(t, configured.ProbePhrases, "hello")
	configured.ScopePolicies = map[dto.PromptAuditScope]ScopePolicy{
		dto.PromptScopeUser:       {LibraryIDs: []string{"one"}, ModelAudit: true},
		dto.PromptScopeToolResult: {LibraryIDs: []string{"two"}, ModelAudit: false},
	}
	assert.Equal(t, configured.PolicyFor(dto.PromptScopeUser), configured.PolicyFor(dto.PromptScopeAgentContext))
	assert.Equal(t, configured.PolicyFor(dto.PromptScopeUser), configured.PolicyFor(dto.PromptScopeSkill))
	assert.Equal(t, configured.PolicyFor(dto.PromptScopeToolResult), configured.PolicyFor(dto.PromptScopeMCP))
	configured.ScopePolicies[dto.PromptScopeSkill] = ScopePolicy{}
	assert.False(t, configured.PolicyFor(dto.PromptScopeSkill).ModelAudit)
	assert.Empty(t, configured.PolicyFor(dto.PromptScopeSkill).LibraryIDs)
}

func TestPromptAuditCorpusDefaultsAndLimits(t *testing.T) {
	setting := validSetting()
	setting.CorpusDir = ""
	setting.CorpusMediaMaxMB = 0
	setting.CorpusPackMaxMB = 0
	setting.CorpusPackMaxHours = 0
	setting.CorpusMaxLocalGB = 0
	setting.CorpusHotRetentionHours = 0
	require.NoError(t, setting.ValidateConfig())
	assert.False(t, setting.CorpusEnabled)
	assert.Equal(t, DefaultCorpusDir, setting.CorpusDir)
	assert.Equal(t, DefaultCorpusMediaMaxMB, setting.CorpusMediaMaxMB)
	assert.Equal(t, DefaultCorpusPackMaxMB, setting.CorpusPackMaxMB)
	assert.Equal(t, DefaultCorpusPackMaxHours, setting.CorpusPackMaxHours)
	assert.Equal(t, DefaultCorpusMaxLocalGB, setting.CorpusMaxLocalGB)
	assert.Equal(t, DefaultCorpusHotRetentionHours, setting.CorpusHotRetentionHours)

	for _, mutate := range []func(*PromptAuditSetting){
		func(value *PromptAuditSetting) { value.CorpusDir = "relative/corpus" },
		func(value *PromptAuditSetting) { value.CorpusMediaMaxMB = 65 },
		func(value *PromptAuditSetting) { value.CorpusPackMaxMB = 4097 },
		func(value *PromptAuditSetting) { value.CorpusPackMaxHours = 169 },
		func(value *PromptAuditSetting) { value.CorpusMaxLocalGB = 1025 },
		func(value *PromptAuditSetting) { value.CorpusHotRetentionHours = 8761 },
	} {
		invalid := validSetting()
		mutate(&invalid)
		assert.Error(t, invalid.ValidateConfig())
	}
}

func intPtr(value int) *int {
	return &value
}

func validSetting() PromptAuditSetting {
	return PromptAuditSetting{
		Mode:                   ModeBlocking,
		OutputMode:             ModeOff,
		BlockingLatestTurnOnly: true,
		ManualWordlistAction:   WordlistActionBlock,
		EnabledCategories:      append([]string(nil), AllCategoryIDs...),
		ControversialBlocks:    []string{"jailbreak", "pii", "suicide_and_self_harm"},
		AllGroups:              true,
		Endpoints:              []Endpoint{{ID: "primary", BaseURL: "https://guard.example.com", Token: "secret", Model: DefaultModel, TimeoutMS: DefaultEndpointTimeoutMS, InputLimit: DefaultEndpointInputLimit, Concurrency: DefaultEndpointConcurrency, Enabled: true}},
		TotalTimeoutMS:         DefaultTotalTimeoutMS,
		ChunkOverlap:           DefaultChunkOverlap,
		ChunkConcurrency:       DefaultChunkConcurrency,
		CacheTTLSeconds:        DefaultCacheTTLSeconds,
		WorkerCount:            DefaultWorkerCount,
		MaxAttempts:            DefaultMaxAttempts,
		RetentionDays:          DefaultRetentionDays,
		GlobalConcurrency:      DefaultGlobalConcurrency,
		EndpointConcurrency:    DefaultEndpointConcurrency,
		OutputMaxBytes:         DefaultOutputMaxBytes,
		OutputMemoryBytes:      DefaultOutputMemoryBytes,
	}
}

func TestPromptAuditSettingValidation(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*PromptAuditSetting)
		wantErr string
	}{
		{name: "valid", mutate: func(*PromptAuditSetting) {}},
		{name: "shared content keeps a one day local window", mutate: func(setting *PromptAuditSetting) {
			setting.SharedContentEnabled = true
			setting.RetentionDays = 1
		}},
		{name: "shared content allows a seven day local window", mutate: func(setting *PromptAuditSetting) {
			setting.SharedContentEnabled = true
			setting.RetentionDays = 7
		}},
		{name: "legacy shared mode permits no row retention", mutate: func(setting *PromptAuditSetting) {
			setting.SharedContentEnabled = true
			setting.RetentionDays = 0
		}},
		{name: "legacy shared mode does not cap row retention", mutate: func(setting *PromptAuditSetting) {
			setting.SharedContentEnabled = true
			setting.RetentionDays = 8
		}},
		{name: "token optional for private nodes", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Token = "" }},
		{name: "invalid mode", mutate: func(setting *PromptAuditSetting) { setting.Mode = "audit" }, wantErr: "mode"},
		{name: "invalid resume input mode", mutate: func(setting *PromptAuditSetting) { setting.ResumeMode = "audit" }, wantErr: "resume input"},
		{name: "invalid resume output mode", mutate: func(setting *PromptAuditSetting) { setting.ResumeOutputMode = "audit" }, wantErr: "resume output"},
		{name: "invalid URL", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].BaseURL = "file:///tmp/reviewer" }, wantErr: "HTTP(S)"},
		{name: "URL credentials", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].BaseURL = "https://user:pass@example.com" }, wantErr: "credentials"},
		{name: "URL query", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].BaseURL = "https://example.com?q=secret" }, wantErr: "query"},
		{name: "invalid timeout", mutate: func(setting *PromptAuditSetting) { setting.TotalTimeoutMS = 0 }, wantErr: "total timeout"},
		{name: "more than three retries", mutate: func(setting *PromptAuditSetting) { setting.MaxAttempts = MaxAttemptsLimit + 1 }, wantErr: "max attempts"},
		{name: "invalid input limit", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].InputLimit = 128 }, wantErr: "input limit"},
		{name: "overlap reaches limit", mutate: func(setting *PromptAuditSetting) { setting.ChunkOverlap = setting.Endpoints[0].InputLimit }, wantErr: "overlap"},
		{name: "chunk concurrency out of range", mutate: func(setting *PromptAuditSetting) { setting.ChunkConcurrency = 17 }, wantErr: "chunk concurrency"},
		{name: "unknown category", mutate: func(setting *PromptAuditSetting) { setting.EnabledCategories = []string{"future"} }, wantErr: "unknown"},
		{name: "duplicate category", mutate: func(setting *PromptAuditSetting) { setting.EnabledCategories = []string{"pii", "pii"} }, wantErr: "duplicate"},
		{name: "selected groups required", mutate: func(setting *PromptAuditSetting) { setting.AllGroups = false }, wantErr: "group"},
		{name: "enabled endpoint required", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Enabled = false }, wantErr: "enabled endpoint"},
		{name: "output direction required", mutate: func(setting *PromptAuditSetting) {
			setting.OutputMode = ModeBlocking
			setting.Endpoints[0].Directions = []string{"input"}
		}, wantErr: "output classification"},
		{name: "invalid direction", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Directions = []string{"future"} }, wantErr: "invalid direction"},
		{name: "review endpoint required", mutate: func(setting *PromptAuditSetting) { setting.ReviewEnabled = true }, wantErr: "review endpoint"},
		{name: "full prompt limit omitted uses default", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = nil }},
		{name: "full prompt limit zero keeps everything", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(0) }},
		{name: "full prompt limit at floor", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(MinFullPromptMaxRunes) }},
		{name: "full prompt limit below floor", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(MinFullPromptMaxRunes - 1) }, wantErr: "full prompt retention limit"},
		{name: "full prompt limit at ceiling", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(MaxFullPromptMaxRunes) }},
		{name: "full prompt limit negative", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(-1) }, wantErr: "full prompt retention limit"},
		{name: "full prompt limit above ceiling", mutate: func(setting *PromptAuditSetting) { setting.FullPromptMaxRunes = intPtr(MaxFullPromptMaxRunes + 1) }, wantErr: "full prompt retention limit"},
		{name: "endpoint protocol omitted is allowed", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Protocol = "" }},
		{name: "endpoint protocol qwen3guard", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Protocol = EndpointProtocolQwen3Guard }},
		{name: "unknown endpoint protocol", mutate: func(setting *PromptAuditSetting) { setting.Endpoints[0].Protocol = "chat" }, wantErr: "protocol"},
		{name: "typesafe endpoint", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
			setting.Endpoints[0].Model = ""
			setting.Endpoints[0].BlockThreshold = DefaultBlockThreshold
			setting.Endpoints[0].ReviewThreshold = DefaultReviewThreshold
		}},
		{name: "typesafe thresholds default when omitted", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
		}},
		{name: "typesafe review threshold above block threshold", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
			setting.Endpoints[0].ReviewThreshold = 0.8
			setting.Endpoints[0].BlockThreshold = 0.6
		}, wantErr: "thresholds"},
		{name: "typesafe block threshold above one", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
			setting.Endpoints[0].BlockThreshold = 1.2
		}, wantErr: "thresholds"},
		{name: "typesafe input limit above the API maximum", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
			setting.Endpoints[0].InputLimit = TypeSafeMaxInputLimit + 1
		}, wantErr: "input limit"},
		{name: "typesafe node cannot review", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
			setting.Endpoints[0].Purpose = EndpointPurposeReview
		}, wantErr: "typesafe protocol"},
		{name: "semantic probe threshold omitted uses default", mutate: func(setting *PromptAuditSetting) {
			setting.ProbeSemanticEnabled = true
			setting.ProbeSemanticThreshold = 0
			setting.Endpoints[0].Protocol = EndpointProtocolTypeSafe
		}},
		{name: "semantic probe threshold above one", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticThreshold = 1.5 }, wantErr: "semantic probe threshold"},
		{name: "semantic probe threshold negative", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticThreshold = -0.2 }, wantErr: "semantic probe threshold"},
		{name: "semantic probe threshold at one", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticThreshold = 1 }},
		{name: "semantic probe requires a typesafe node", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticEnabled = true }, wantErr: "typesafe classification endpoint"},
		{name: "semantic probe ignores a disabled typesafe node", mutate: func(setting *PromptAuditSetting) {
			setting.ProbeSemanticEnabled = true
			setting.Endpoints = append(setting.Endpoints, Endpoint{ID: "jev", Protocol: EndpointProtocolTypeSafe, BaseURL: "https://api.typesafe.ai", Enabled: false, TimeoutMS: DefaultEndpointTimeoutMS, InputLimit: DefaultEndpointInputLimit, Concurrency: DefaultEndpointConcurrency})
		}, wantErr: "typesafe classification endpoint"},
		{name: "moderation endpoint defaults model and allows zero thresholds", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolModeration
			setting.Endpoints[0].Model = ""
			setting.Endpoints[0].BlockThreshold = 0
			setting.Endpoints[0].ReviewThreshold = 0
		}},
		{name: "moderation endpoint allows custom thresholds", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolModeration
			setting.Endpoints[0].Model = DefaultModerationModel
			setting.Endpoints[0].ReviewThreshold = 0.5
			setting.Endpoints[0].BlockThreshold = 0.8
		}},
		{name: "moderation endpoint rejects partial zero threshold", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolModeration
			setting.Endpoints[0].BlockThreshold = 0.8
			setting.Endpoints[0].ReviewThreshold = 0
		}, wantErr: "moderation thresholds"},
		{name: "moderation endpoint rejects review above block", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolModeration
			setting.Endpoints[0].ReviewThreshold = 0.9
			setting.Endpoints[0].BlockThreshold = 0.7
		}, wantErr: "moderation thresholds"},
		{name: "moderation node cannot review", mutate: func(setting *PromptAuditSetting) {
			setting.Endpoints[0].Protocol = EndpointProtocolModeration
			setting.Endpoints[0].Purpose = EndpointPurposeReview
		}, wantErr: "moderation protocol"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setting := validSetting()
			test.mutate(&setting)
			err := setting.ValidateConfig()
			if test.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.wantErr)
		})
	}
}

func TestOffModeAllowsNoEndpointAndSnapshotIsDeepCopied(t *testing.T) {
	setting := validSetting()
	setting.Mode = ModeOff
	setting.Endpoints = nil
	require.NoError(t, setting.ValidateConfig())

	setting.PublishConfig()
	first := GetSetting()
	require.NotEmpty(t, first.ConfigVersion)
	first.EnabledCategories[0] = "mutated"
	second := GetSetting()
	assert.Equal(t, AllCategoryIDs[0], second.EnabledCategories[0])
}

// The settings screen sends 0 for "keep the whole request", so 0 must survive
// the resolver unchanged while an omitted field still falls back to the default.
func TestFullPromptRetentionLimitResolvesUnsetToDefault(t *testing.T) {
	setting := validSetting()

	setting.FullPromptMaxRunes = nil
	assert.Equal(t, DefaultFullPromptMaxRunes, setting.FullPromptRetentionLimit())
	setting.SharedContentEnabled = true
	assert.Equal(t, DefaultFullPromptMaxRunes, setting.FullPromptRetentionLimit(), "shared content no longer removes the bounded default")

	setting.FullPromptMaxRunes = intPtr(0)
	assert.Equal(t, 0, setting.FullPromptRetentionLimit())

	setting.FullPromptMaxRunes = intPtr(2048)
	assert.Equal(t, 2048, setting.FullPromptRetentionLimit())

	setting.FullPromptMaxRunes = intPtr(MaxFullPromptMaxRunes)
	assert.Equal(t, MaxFullPromptMaxRunes, setting.FullPromptRetentionLimit())
}

func TestOutputCaptureLimitFollowsCompleteRetentionSetting(t *testing.T) {
	setting := validSetting()
	assert.Equal(t, DefaultOutputMaxBytes, setting.OutputCaptureLimit())
	setting.SharedContentEnabled = true
	setting.FullPromptMaxRunes = nil
	assert.Equal(t, DefaultOutputMaxBytes, setting.OutputCaptureLimit())

	setting.FullPromptMaxRunes = intPtr(0)
	assert.Equal(t, UnlimitedOutputCapture, setting.OutputCaptureLimit())

	setting.FullPromptMaxRunes = intPtr(2048)
	assert.Equal(t, DefaultOutputMaxBytes, setting.OutputCaptureLimit())
}

func TestSettingFingerprintTracksBlockingLatestTurnOnly(t *testing.T) {
	// promptAuditCacheKey mixes ConfigVersion into its digest, so a fingerprint
	// that ignored this field would keep serving a verdict computed under the
	// other scan scope after an operator flips the switch. The stale verdict is
	// indistinguishable from a correct one, which is why this needs a test.
	setting := validSetting()
	original := GetSetting()
	t.Cleanup(func() { original.PublishConfig() })
	narrow := settingFingerprint(setting)

	setting.BlockingLatestTurnOnly = false
	wide := settingFingerprint(setting)

	assert.NotEqual(t, narrow, wide)

	setting.BlockingLatestTurnOnly = true
	setting.PublishConfig()
	published := GetSetting().ConfigVersion
	setting.BlockingLatestTurnOnly = false
	setting.PublishConfig()
	assert.NotEqual(t, published, GetSetting().ConfigVersion)
}

func TestSettingFingerprintTracksChunkConcurrency(t *testing.T) {
	// The batch boundary decides where a blocked chunk stops the scan, so two
	// values can record different category evidence for identical text. Without
	// the fingerprint entry, promptAuditCacheKey would keep serving a verdict
	// computed under the other batch size, and the difference would be invisible.
	setting := validSetting()
	serial := settingFingerprint(setting)
	setting.ChunkConcurrency = DefaultChunkConcurrency + 1
	assert.NotEqual(t, serial, settingFingerprint(setting))
}

func TestSettingFingerprintTracksTheJevFields(t *testing.T) {
	// Each of these fields changes what a node is asked or how its answer is
	// read, and the probe answer is cached on its own. A fingerprint that ignored
	// them would keep serving a verdict computed under the previous node protocol
	// or threshold, and the stale verdict is indistinguishable from a correct one.
	typesafe := func(setting *PromptAuditSetting) {
		setting.Endpoints = []Endpoint{{ID: "jev", Protocol: EndpointProtocolTypeSafe, BaseURL: "https://api.typesafe.ai", Model: DefaultTypeSafeModel, TimeoutMS: DefaultEndpointTimeoutMS, InputLimit: DefaultEndpointInputLimit, Concurrency: DefaultEndpointConcurrency, Enabled: true, Purpose: EndpointPurposeClassify, BlockThreshold: DefaultBlockThreshold, ReviewThreshold: DefaultReviewThreshold}}
	}
	for _, test := range []struct {
		name   string
		mutate func(*PromptAuditSetting)
	}{
		{name: "node protocol", mutate: func(setting *PromptAuditSetting) {
			typesafe(setting)
			setting.Endpoints[0].Protocol = EndpointProtocolQwen3Guard
		}},
		{name: "block threshold", mutate: func(setting *PromptAuditSetting) {
			typesafe(setting)
			setting.Endpoints[0].BlockThreshold = DefaultBlockThreshold - 0.1
		}},
		{name: "review threshold", mutate: func(setting *PromptAuditSetting) {
			typesafe(setting)
			setting.Endpoints[0].ReviewThreshold = DefaultReviewThreshold - 0.1
		}},
		{name: "semantic probe switch", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticEnabled = true }},
		{name: "semantic probe threshold", mutate: func(setting *PromptAuditSetting) { setting.ProbeSemanticThreshold = 0.5 }},
		{name: "base64 expansion", mutate: func(setting *PromptAuditSetting) { setting.ExpandBase64 = !setting.ExpandBase64 }},
		{name: "administrator scope", mutate: func(setting *PromptAuditSetting) { setting.IncludeAdmins = !setting.IncludeAdmins }},
	} {
		t.Run(test.name, func(t *testing.T) {
			setting := validSetting()
			before := settingFingerprint(setting)
			test.mutate(&setting)
			assert.NotEqual(t, before, settingFingerprint(setting))
		})
	}
}

func TestChunkConcurrencyAboveEndpointBudgetIsAccepted(t *testing.T) {
	// promptAuditBatchSize clamps the batch to the smaller budget, so the pair is
	// valid. Rejecting it would instead block every settings save after an
	// operator lowers endpoint concurrency while leaving chunk concurrency at its
	// default, which is an upgrade hazard rather than a safety gain.
	setting := validSetting()
	setting.EndpointConcurrency = 2
	setting.ChunkConcurrency = DefaultChunkConcurrency
	require.NoError(t, setting.ValidateConfig())
}

func TestBlockingLatestTurnOnlyOptionKeyReachesTheField(t *testing.T) {
	// Guards the json tag end to end. A typo would make the controller persist a
	// key that never lands on the field, silently disabling the switch while the
	// UI kept reporting it. UpdateFromDB is the exact path
	// model.SyncPromptInspectionOptions uses to apply persisted values.
	original := GetSetting()
	t.Cleanup(func() { original.PublishConfig() })

	setting := validSetting()
	setting.BlockingLatestTurnOnly = true
	setting.PublishConfig()
	require.True(t, GetSetting().BlockingLatestTurnOnly)

	changed, err := config.GlobalConfig.UpdateFromDB("prompt_audit", map[string]string{"blocking_latest_turn_only": "false"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, GetSetting().BlockingLatestTurnOnly)
}

func TestAdministratorScopeAndRecordingOptionKeysReachTheFields(t *testing.T) {
	// Guards the json tags end to end, like the conversation-window switch: a
	// typo would persist a key that never lands on the field, silently disabling
	// the switch while the UI kept reporting it. Both ship enabled, so an
	// upgraded deployment keeps administrators inside the audit and keeps
	// recording every request until an operator decides otherwise.
	original := GetSetting()
	t.Cleanup(func() {
		_, err := config.GlobalConfig.UpdateFromDB("prompt_audit", map[string]string{"include_admins": "true", "record_all": "true"})
		require.NoError(t, err)
		original.PublishConfig()
	})
	_, err := config.GlobalConfig.UpdateFromDB("prompt_audit", map[string]string{"include_admins": "true", "record_all": "true"})
	require.NoError(t, err)
	assert.True(t, GetSetting().IncludeAdmins)
	assert.True(t, GetSetting().RecordAll)

	changed, err := config.GlobalConfig.UpdateFromDB("prompt_audit", map[string]string{"include_admins": "false", "record_all": "false"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, GetSetting().IncludeAdmins)
	assert.False(t, GetSetting().RecordAll)
}

func TestLegacyActiveModesPopulateResumeModes(t *testing.T) {
	configured := validSetting()
	configured.ResumeMode = ""
	configured.ResumeOutputMode = ""
	manager := config.NewConfigManager()
	manager.Register("prompt_audit", &configured)

	require.NoError(t, manager.LoadFromDB(map[string]string{
		"prompt_audit.mode":        ModeBlocking,
		"prompt_audit.output_mode": ModeAsyncAudit,
	}))

	assert.Equal(t, ModeBlocking, configured.ResumeMode)
	assert.Equal(t, ModeAsyncAudit, configured.ResumeOutputMode)
}

func TestGroupSelection(t *testing.T) {
	setting := validSetting()
	setting.AllGroups = false
	setting.Groups = []string{"paid", "vip"}
	require.NoError(t, setting.ValidateConfig())
	setting.PublishConfig()
	snapshot := GetSetting()
	assert.True(t, snapshot.AppliesToGroup("paid"))
	assert.True(t, snapshot.AppliesToGroup("auto"))
	assert.False(t, snapshot.AppliesToGroup("default"))
}
