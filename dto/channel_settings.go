package dto

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/pkg/boundedmap"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type ChannelSettings struct {
	TaskPluginKey             string `json:"task_plugin_key,omitempty"`
	ForceFormat               bool   `json:"force_format,omitempty"`
	ThinkingToContent         bool   `json:"thinking_to_content,omitempty"`
	Proxy                     string `json:"proxy"`
	PassThroughBodyEnabled    bool   `json:"pass_through_body_enabled,omitempty"`
	ResponsesWebSocketEnabled bool   `json:"responses_websocket_enabled,omitempty"`
	SystemPrompt              string `json:"system_prompt,omitempty"`
	SystemPromptOverride      bool   `json:"system_prompt_override,omitempty"`
	// TaskExtendPluginKeys lists the task plugins a New API channel (type 60)
	// is extended with. The upstream gateway may host many plugins, so the
	// channel serves every listed plugin's models while the request still pins
	// the executing plugin. TaskPluginKey remains the single type-61 binding
	// and stays valid on a New API channel as well.
	TaskExtendPluginKeys []string `json:"task_extend_plugin_keys,omitempty"`
	// HTTPProtocol controls outbound HTTP version negotiation for this channel.
	// Accepted values: "", "auto" (default), "http1".
	HTTPProtocol string `json:"http_protocol,omitempty"`
	// HTTP2ConnectionShards spreads HTTP/2 traffic across N independent transports
	// (1-8). Zero/unset means 1. Ignored when HTTPProtocol is "http1".
	HTTP2ConnectionShards int `json:"http2_connection_shards,omitempty"`
	// TLSInsecureSkipVerify accepts upstream certificates that fail
	// verification, such as self-signed ones, for this channel only.
	TLSInsecureSkipVerify bool `json:"tls_insecure_skip_verify,omitempty"`
	// NoChargeEmptyFailure refunds a stream that ends without an upstream
	// event when the provider does not charge for an empty failure.
	NoChargeEmptyFailure bool `json:"no_charge_empty_failure,omitempty"`
	// RequestPlugins lists the request plugin instances the channel binds,
	// by instance id, in run order.
	RequestPlugins []string `json:"request_plugins,omitempty"`
}

// BindsTaskPlugin reports whether the channel is bound to the task plugin,
// either through the single binding or the New API extension list.
func (s ChannelSettings) BindsTaskPlugin(key string) bool {
	if key == "" {
		return false
	}
	return s.TaskPluginKey == key || slices.Contains(s.TaskExtendPluginKeys, key)
}

// TaskPluginBindings returns the sorted, de-duplicated set of task plugins the
// channel binds through either field, so callers can compare bindings as a set.
func (s ChannelSettings) TaskPluginBindings() []string {
	bindings := make([]string, 0, len(s.TaskExtendPluginKeys)+1)
	if s.TaskPluginKey != "" {
		bindings = append(bindings, s.TaskPluginKey)
	}
	for _, key := range s.TaskExtendPluginKeys {
		if key != "" && !slices.Contains(bindings, key) {
			bindings = append(bindings, key)
		}
	}
	slices.Sort(bindings)
	return bindings
}

const (
	HTTPProtocolAuto         = "auto"
	HTTPProtocolHTTP1        = "http1"
	MaxHTTP2ConnectionShards = 8
)

// ValidateHTTPTransport validates save-time HTTP transport channel settings.
func (s *ChannelSettings) ValidateHTTPTransport() error {
	if s == nil {
		return nil
	}
	protocol := strings.ToLower(strings.TrimSpace(s.HTTPProtocol))
	switch protocol {
	case "", HTTPProtocolAuto, HTTPProtocolHTTP1:
	default:
		return fmt.Errorf("invalid http_protocol: %s", s.HTTPProtocol)
	}
	if s.HTTP2ConnectionShards < 0 || s.HTTP2ConnectionShards > MaxHTTP2ConnectionShards {
		return fmt.Errorf("invalid http2_connection_shards: %d", s.HTTP2ConnectionShards)
	}
	if protocol == HTTPProtocolHTTP1 && s.HTTP2ConnectionShards > 1 {
		return fmt.Errorf("http2_connection_shards must be 1 when http_protocol is http1")
	}
	return nil
}

type VertexKeyType string

const (
	VertexKeyTypeJSON   VertexKeyType = "json"
	VertexKeyTypeAPIKey VertexKeyType = "api_key"
)

type AwsKeyType string

const (
	AwsKeyTypeAKSK   AwsKeyType = "ak_sk" // 默认
	AwsKeyTypeApiKey AwsKeyType = "api_key"
)

type AwsApiType string

const (
	AwsApiTypeInvokeModel AwsApiType = "invoke_model"
	AwsApiTypeMantle      AwsApiType = "mantle"
)

type ClientAccessPolicy struct {
	Mode    string   `json:"mode"`
	Clients []string `json:"clients"`
}

type ChannelModelConcurrencyLimit struct {
	ModelName        string `json:"model_name"`
	ConcurrencyLimit int    `json:"concurrency_limit"`
}

type ChannelOtherSettings struct {
	AzureResponsesVersion              string                `json:"azure_responses_version,omitempty"`
	VertexKeyType                      VertexKeyType         `json:"vertex_key_type,omitempty"`    // "json" or "api_key"
	VertexProjectID                    string                `json:"vertex_project_id,omitempty"`  // 仅当 vertex_key_type=api_key 时使用；JSON 模式下从 service account 解析
	VertexAPIVersion                   string                `json:"vertex_api_version,omitempty"` // Google 模型（Gemini、Imagen）请求路径版本："v1"（默认）或 "v1beta1"
	OpenRouterEnterprise               *bool                 `json:"openrouter_enterprise,omitempty"`
	ClaudeBetaQuery                    bool                  `json:"claude_beta_query,omitempty"`          // Claude 渠道是否强制追加 ?beta=true
	AllowAlphaSearch                   bool                  `json:"allow_alpha_search,omitempty"`         // 是否允许默认 OpenAI 渠道转发 /v1/alpha/search（默认关闭）
	AllowServiceTier                   bool                  `json:"allow_service_tier,omitempty"`         // 是否允许 service_tier 透传（默认过滤以避免额外计费）
	AllowInferenceGeo                  bool                  `json:"allow_inference_geo,omitempty"`        // 是否允许 inference_geo 透传（仅 Claude，默认过滤以满足数据驻留合规
	AllowSpeed                         bool                  `json:"allow_speed,omitempty"`                // 是否允许 speed 透传（仅 Claude，默认过滤以避免意外切换推理速度模式）
	AllowSafetyIdentifier              bool                  `json:"allow_safety_identifier,omitempty"`    // 是否允许 safety_identifier 透传（默认过滤以保护用户隐私）
	DisableStore                       bool                  `json:"disable_store,omitempty"`              // 是否禁用 store 透传（默认允许透传，禁用后可能导致 Codex 无法使用）
	AllowIncludeObfuscation            bool                  `json:"allow_include_obfuscation,omitempty"`  // 是否允许 stream_options.include_obfuscation 透传（默认过滤以避免关闭流混淆保护）
	ChatCacheControl                   *bool                 `json:"chat_cache_control,omitempty"`
	DisableTaskPollingSleep            bool                  `json:"disable_task_polling_sleep,omitempty"` // 是否跳过异步任务轮询间隔
	DifyRequireSuccessfulWorkflow      bool                  `json:"dify_require_successful_workflow,omitempty"`
	AwsKeyType                         AwsKeyType            `json:"aws_key_type,omitempty"`
	AwsApiType                         AwsApiType            `json:"aws_api_type,omitempty"`
	UpstreamModelUpdateCheckEnabled    bool                  `json:"upstream_model_update_check_enabled,omitempty"`     // 是否检测上游模型更新
	UpstreamModelUpdateAutoSyncEnabled bool                  `json:"upstream_model_update_auto_sync_enabled,omitempty"` // 是否自动同步上游模型更新
	UpstreamModelUpdateIgnoredModels   []string              `json:"upstream_model_update_ignored_models,omitempty"`    // 手动忽略的模型
	AdvancedCustom                     *AdvancedCustomConfig `json:"advanced_custom,omitempty"`
	// OllamaOpenAIChat routes Ollama chat completions to the OpenAI-compatible
	// /v1/chat/completions endpoint. When unset, chat completions keep using
	// the native /api/chat protocol.
	OllamaOpenAIChat bool `json:"ollama_openai_chat,omitempty"`
	// ToolLossPolicy is a channel-level opt-in for request-phase conversion
	// rejection. Empty follows the default allow policy. Accepted values:
	// "", "allow", "safe", "strict".
	ToolLossPolicy         string                         `json:"tool_loss_policy,omitempty"`
	ProtocolCapabilities   *ProtocolCapabilities          `json:"protocol_capabilities,omitempty"`
	ProtocolPolicy         *ProtocolPolicy                `json:"protocol_policy,omitempty"`
	ClientPolicy           ClientAccessPolicy             `json:"client_policy,omitempty"`
	AdmissionControl       *ChannelAdmissionControl       `json:"admission_control,omitempty"`
	ModelConcurrencyLimits []ChannelModelConcurrencyLimit `json:"model_concurrency_limits,omitempty"`
	QuotaCooldown          *ChannelQuotaCooldown          `json:"quota_cooldown,omitempty"`
	// DisableModelOnError narrows automatic disabling from the whole channel to
	// the (group, model) that actually failed. Default false keeps the legacy
	// channel-level behavior.
	DisableModelOnError bool `json:"disable_model_on_error,omitempty"`
	// PromptAuditExempt skips prompt inspection for traffic this channel serves.
	// The request is still stored as an uninspected audit record while recording
	// is on, so the gateway keeps a record of what passed through it.
	PromptAuditExempt bool `json:"prompt_audit_exempt,omitempty"`
	// SensitiveWordsReplace is the legacy channel compatibility transform. It
	// applies literal replacements to system/developer prompt text after request
	// plugin effects and before the final upstream egress check.
	SensitiveWordsReplace map[string]string `json:"sensitive_words_replace,omitempty"`
	// SensitivePatternsReplace is the legacy channel compatibility transform. It
	// applies ordered Go RE2 replacements to system/developer prompt text after
	// request plugin effects. An empty replacement removes matching text.
	SensitivePatternsReplace []SensitivePromptPatternReplacement `json:"sensitive_patterns_replace,omitempty"`
	// ContextLimits declares per-model context windows (in tokens) for the
	// models served by this channel. The first rule whose model_pattern matches
	// wins. Declared values are advertised through the models listing so
	// clients can compact before the window fills; an empty list defers to the
	// global per-model declaration.
	ContextLimits []ChannelContextLimitRule `json:"context_limits,omitempty"`
	// PluginConfig is the config a type-61 channel gives its plugin, checked
	// against the plugin's meta.channelConfig when the channel is saved.
	PluginConfig json.RawMessage `json:"plugin_config,omitempty"`
	// PluginRoutes switches relay routes of a type-61 channel's plugin on or
	// off, keyed by route (see pluginkit.RelayRouteKey). Only entries that
	// differ from the route's default are kept.
	PluginRoutes map[string]bool `json:"plugin_routes,omitempty"`
}

// ChannelUpstreamModelState contains background detector output. It is stored
// separately from ChannelOtherSettings and embedded in channel API settings
// responses for compatibility with existing clients.
type ChannelUpstreamModelState struct {
	LastCheckTime      int64    `json:"upstream_model_update_last_check_time,omitempty"`
	LastDetectedModels []string `json:"upstream_model_update_last_detected_models,omitempty"`
	LastRemovedModels  []string `json:"upstream_model_update_last_removed_models,omitempty"`
}

const (
	ChannelQuotaCooldownModeFixed    = "fixed"
	ChannelQuotaCooldownModeDaily    = "daily_reset"
	ChannelQuotaCooldownModeUpstream = "upstream_reset"

	ChannelQuotaCooldownScopeChannel         = "channel"
	ChannelQuotaCooldownScopeModel           = "model"
	ChannelQuotaCooldownScopeCredential      = "credential"
	ChannelQuotaCooldownScopeModelCredential = "model_credential"
)

// ChannelQuotaCooldown controls channel-local handling of explicit upstream
// quota exhaustion. A missing setting leaves quota cooldown disabled.
type ChannelQuotaCooldown struct {
	Enabled                 bool     `json:"enabled"`
	Mode                    string   `json:"mode,omitempty"`
	DurationSeconds         int      `json:"duration_seconds,omitempty"`
	DailyResetTime          string   `json:"daily_reset_time,omitempty"`
	Timezone                string   `json:"timezone,omitempty"`
	FallbackDurationSeconds int      `json:"fallback_duration_seconds,omitempty"`
	MatchPhrases            []string `json:"match_phrases,omitempty"`
}

const (
	minChannelQuotaCooldownSeconds = 60
	maxChannelQuotaCooldownSeconds = 30 * 24 * 60 * 60
	maxChannelQuotaCooldownPhrases = 50
	maxChannelQuotaPhraseLength    = 256
)

func (settings *ChannelQuotaCooldown) Validate() error {
	if settings == nil || !settings.Enabled {
		return nil
	}
	switch settings.Mode {
	case ChannelQuotaCooldownModeFixed:
		if settings.DurationSeconds < minChannelQuotaCooldownSeconds || settings.DurationSeconds > maxChannelQuotaCooldownSeconds {
			return fmt.Errorf("quota_cooldown.duration_seconds must be between %d and %d", minChannelQuotaCooldownSeconds, maxChannelQuotaCooldownSeconds)
		}
	case ChannelQuotaCooldownModeDaily:
		if _, err := parseChannelQuotaResetClock(settings.DailyResetTime); err != nil {
			return fmt.Errorf("quota_cooldown.daily_reset_time: %w", err)
		}
		if _, err := time.LoadLocation(settings.Timezone); err != nil {
			return fmt.Errorf("quota_cooldown.timezone is invalid")
		}
		if err := validateChannelQuotaFallback(settings.FallbackDurationSeconds); err != nil {
			return err
		}
	case ChannelQuotaCooldownModeUpstream:
		if err := validateChannelQuotaFallback(settings.FallbackDurationSeconds); err != nil {
			return err
		}
	default:
		return fmt.Errorf("quota_cooldown.mode must be fixed, daily_reset, or upstream_reset")
	}
	if len(settings.MatchPhrases) > maxChannelQuotaCooldownPhrases {
		return fmt.Errorf("quota_cooldown.match_phrases must not exceed %d entries", maxChannelQuotaCooldownPhrases)
	}
	seen := make(map[string]struct{}, len(settings.MatchPhrases))
	for i, phrase := range settings.MatchPhrases {
		phrase = strings.TrimSpace(phrase)
		if phrase == "" || utf8.RuneCountInString(phrase) > maxChannelQuotaPhraseLength {
			return fmt.Errorf("quota_cooldown.match_phrases[%d] must be between 1 and %d characters", i, maxChannelQuotaPhraseLength)
		}
		key := strings.ToLower(phrase)
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("quota_cooldown.match_phrases contains a duplicate")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateChannelQuotaFallback(seconds int) error {
	if seconds < minChannelQuotaCooldownSeconds || seconds > maxChannelQuotaCooldownSeconds {
		return fmt.Errorf("quota_cooldown.fallback_duration_seconds must be between %d and %d", minChannelQuotaCooldownSeconds, maxChannelQuotaCooldownSeconds)
	}
	return nil
}

func parseChannelQuotaResetClock(value string) (time.Duration, error) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("time must use HH:mm format")
	}
	return time.Duration(parsed.Hour())*time.Hour + time.Duration(parsed.Minute())*time.Minute, nil
}

// ChannelQuotaCooldownState records one active, secret-free quota exclusion.
// CredentialFingerprint is a one-way hash, never a raw provider key.
type ChannelQuotaCooldownState struct {
	Scope                 string `json:"scope"`
	Group                 string `json:"group,omitempty"`
	Model                 string `json:"model,omitempty"`
	UpstreamModel         string `json:"upstream_model,omitempty"`
	CredentialFingerprint string `json:"credential_fingerprint,omitempty"`
	Until                 int64  `json:"until"`
	Reason                string `json:"reason,omitempty"`
	CreatedAt             int64  `json:"created_at"`
}

// ChannelDisableReason is the administrator-visible explanation for a
// currently unavailable channel or a partial model/credential cooldown.
type ChannelDisableReason struct {
	Source string `json:"source"`
	Scope  string `json:"scope"`
	Model  string `json:"model,omitempty"`
	Until  int64  `json:"until,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// SensitivePromptPatternReplacement replaces matches in upstream system
// prompt text. Pattern uses Go RE2 syntax and Replacement supports $1/${1}.
type SensitivePromptPatternReplacement struct {
	Pattern     string `json:"pattern"`
	Replacement string `json:"replacement"`
}

const (
	maxSensitivePromptReplacementRules = 256
	maxSensitivePromptRuleTextBytes    = 4096
)

// ValidateSensitivePromptReplacements checks literal and RE2 rules before a
// channel configuration is stored.
func (s *ChannelOtherSettings) ValidateSensitivePromptReplacements() error {
	if s == nil {
		return nil
	}
	if len(s.SensitiveWordsReplace) > maxSensitivePromptReplacementRules {
		return fmt.Errorf("sensitive_words_replace must not exceed %d entries", maxSensitivePromptReplacementRules)
	}
	for word, replacement := range s.SensitiveWordsReplace {
		if strings.TrimSpace(word) == "" {
			return fmt.Errorf("sensitive_words_replace contains an empty source")
		}
		if len(word) > maxSensitivePromptRuleTextBytes || len(replacement) > maxSensitivePromptRuleTextBytes {
			return fmt.Errorf("sensitive_words_replace entries must not exceed %d bytes", maxSensitivePromptRuleTextBytes)
		}
	}
	if len(s.SensitivePatternsReplace) > maxSensitivePromptReplacementRules {
		return fmt.Errorf("sensitive_patterns_replace must not exceed %d entries", maxSensitivePromptReplacementRules)
	}
	for i, rule := range s.SensitivePatternsReplace {
		if strings.TrimSpace(rule.Pattern) == "" {
			return fmt.Errorf("sensitive_patterns_replace[%d].pattern is required", i)
		}
		if len(rule.Pattern) > maxSensitivePromptRuleTextBytes || len(rule.Replacement) > maxSensitivePromptRuleTextBytes {
			return fmt.Errorf("sensitive_patterns_replace[%d] entries must not exceed %d bytes", i, maxSensitivePromptRuleTextBytes)
		}
		if _, err := regexp.Compile(rule.Pattern); err != nil {
			return fmt.Errorf("sensitive_patterns_replace[%d].pattern is invalid: %w", i, err)
		}
	}
	return nil
}

type ChannelAdmissionControl struct {
	WaitTimeoutMs       int    `json:"wait_timeout_ms,omitempty"`
	HeartbeatIntervalMs int    `json:"heartbeat_interval_ms,omitempty"`
	MaxWaitingTotal     int    `json:"max_waiting_total,omitempty"`
	MaxWaitingPerUser   int    `json:"max_waiting_per_user,omitempty"`
	SoupMode            string `json:"soup_mode,omitempty"`
	SoupAfterMs         *int   `json:"soup_after_ms,omitempty"`
	SoupIntervalMs      int    `json:"soup_interval_ms,omitempty"`
	SoupRatioPercent    int    `json:"soup_ratio_percent,omitempty"`
	RetryAfterSeconds   int    `json:"retry_after_seconds,omitempty"`
}

const (
	ChannelAdmissionSoupModeInterval = "interval"
	ChannelAdmissionSoupModeRatio    = "ratio"
	ChannelAdmissionSoupModeOff      = "off"
)

func (settings ChannelAdmissionControl) Normalized() ChannelAdmissionControl {
	if settings.WaitTimeoutMs == 0 {
		settings.WaitTimeoutMs = 30_000
	}
	if settings.HeartbeatIntervalMs == 0 {
		settings.HeartbeatIntervalMs = 5_000
	}
	if settings.MaxWaitingTotal == 0 {
		settings.MaxWaitingTotal = 20
	}
	if settings.MaxWaitingPerUser == 0 {
		settings.MaxWaitingPerUser = 5
	}
	if settings.SoupMode == "" {
		settings.SoupMode = ChannelAdmissionSoupModeInterval
	}
	if settings.SoupAfterMs == nil {
		soupAfterMs := 30_000
		settings.SoupAfterMs = &soupAfterMs
	}
	if settings.SoupIntervalMs == 0 {
		settings.SoupIntervalMs = 15_000
	}
	if settings.SoupRatioPercent == 0 {
		settings.SoupRatioPercent = 20
	}
	if settings.RetryAfterSeconds == 0 {
		settings.RetryAfterSeconds = 30
	}
	return settings
}

func (settings ChannelAdmissionControl) Validate() error {
	settings = settings.Normalized()
	if settings.WaitTimeoutMs < 1_000 || settings.WaitTimeoutMs > 300_000 {
		return fmt.Errorf("admission_control.wait_timeout_ms must be between 1000 and 300000")
	}
	if settings.HeartbeatIntervalMs < 1_000 || settings.HeartbeatIntervalMs > 30_000 {
		return fmt.Errorf("admission_control.heartbeat_interval_ms must be between 1000 and 30000")
	}
	if settings.MaxWaitingTotal < 1 || settings.MaxWaitingTotal > 1_000 {
		return fmt.Errorf("admission_control.max_waiting_total must be between 1 and 1000")
	}
	if settings.MaxWaitingPerUser < 1 || settings.MaxWaitingPerUser > settings.MaxWaitingTotal {
		return fmt.Errorf("admission_control.max_waiting_per_user must be between 1 and max_waiting_total")
	}
	if *settings.SoupAfterMs < 0 || *settings.SoupAfterMs > 300_000 {
		return fmt.Errorf("admission_control.soup_after_ms must be between 0 and 300000")
	}
	if settings.SoupIntervalMs < 1_000 || settings.SoupIntervalMs > 600_000 {
		return fmt.Errorf("admission_control.soup_interval_ms must be between 1000 and 600000")
	}
	if settings.SoupRatioPercent < 1 || settings.SoupRatioPercent > 50 {
		return fmt.Errorf("admission_control.soup_ratio_percent must be between 1 and 50")
	}
	if settings.RetryAfterSeconds < 1 || settings.RetryAfterSeconds > 300 {
		return fmt.Errorf("admission_control.retry_after_seconds must be between 1 and 300")
	}
	switch settings.SoupMode {
	case ChannelAdmissionSoupModeInterval, ChannelAdmissionSoupModeRatio, ChannelAdmissionSoupModeOff:
		return nil
	default:
		return fmt.Errorf("admission_control.soup_mode must be interval, ratio, or off")
	}
}

func (settings *ChannelOtherSettings) ValidateAdmissionControl() error {
	if settings == nil || settings.AdmissionControl == nil {
		return nil
	}
	return settings.AdmissionControl.Validate()
}

func (settings *ChannelOtherSettings) ValidateModelConcurrencyLimits() error {
	if settings == nil || len(settings.ModelConcurrencyLimits) == 0 {
		return nil
	}
	if len(settings.ModelConcurrencyLimits) > 500 {
		return fmt.Errorf("at most 500 model concurrency limits can be configured")
	}
	seen := make(map[string]struct{}, len(settings.ModelConcurrencyLimits))
	for _, limit := range settings.ModelConcurrencyLimits {
		modelName := strings.TrimSpace(limit.ModelName)
		if modelName == "" {
			return fmt.Errorf("model_name is required")
		}
		if modelName != limit.ModelName {
			return fmt.Errorf("model_name %q must not include surrounding whitespace", limit.ModelName)
		}
		if _, exists := seen[modelName]; exists {
			return fmt.Errorf("duplicate model_name %q", modelName)
		}
		seen[modelName] = struct{}{}
		if limit.ConcurrencyLimit < 1 || int64(limit.ConcurrencyLimit) > math.MaxInt32 {
			return fmt.Errorf("concurrency_limit for model %q must be between 1 and %d", modelName, math.MaxInt32)
		}
	}
	return nil
}

// ChannelContextLimitRule declares the context window for the models matching
// ModelPattern (regular expression).
type ChannelContextLimitRule struct {
	ModelPattern string `json:"model_pattern"`
	ContextLimit int    `json:"context_limit"`
}

const maxContextLimitTokens = 100_000_000

// ResolveContextLimit returns the declared context window for modelName, or
// false when no rule matches.
func (s *ChannelOtherSettings) ResolveContextLimit(modelName string) (int, bool) {
	if s == nil {
		return 0, false
	}
	for _, rule := range s.ContextLimits {
		matched, err := regexp.MatchString(strings.TrimSpace(rule.ModelPattern), modelName)
		if err != nil || !matched {
			continue
		}
		return rule.ContextLimit, true
	}
	return 0, false
}

// ValidateContextLimits checks rule patterns and bounds.
func (s *ChannelOtherSettings) ValidateContextLimits() error {
	if s == nil {
		return nil
	}
	for i, rule := range s.ContextLimits {
		pattern := strings.TrimSpace(rule.ModelPattern)
		if pattern == "" {
			return fmt.Errorf("context_limits[%d].model_pattern is required", i)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("context_limits[%d].model_pattern is invalid: %w", i, err)
		}
		if rule.ContextLimit <= 0 || rule.ContextLimit > maxContextLimitTokens {
			return fmt.Errorf("context_limits[%d].context_limit must be between 1 and %d", i, maxContextLimitTokens)
		}
	}
	return nil
}

// Disabled model provenance. Manual entries are only cleared by an explicit
// admin action; auto entries carry the upstream failure that disabled them.
const (
	DisabledModelSourceAuto   = "auto"
	DisabledModelSourceManual = "manual"
)

// DisabledModelEntry records one disabled (group, model) pair on a channel.
// It is stored in the channel's other_info (operational state) rather than in
// settings, so ordinary channel edits cannot clobber it.
type DisabledModelEntry struct {
	Group  string `json:"group"`
	Model  string `json:"model"`
	Source string `json:"source"`
	Reason string `json:"reason,omitempty"`
	Time   int64  `json:"time,omitempty"`
}

const (
	ProtocolCapabilityChat      = "chat"
	ProtocolCapabilityMessages  = "messages"
	ProtocolCapabilityResponses = "responses"
	ProtocolCapabilityGemini    = "gemini"

	ProtocolSelectionModeStrict = "strict"
	ProtocolSelectionModeAuto   = "auto"
)

type ProtocolCapabilities struct {
	UpstreamProtocols []string `json:"upstream_protocols,omitempty"`
	AllowConversion   *bool    `json:"allow_conversion,omitempty"`
	// AllowLossyConversion permits protocol conversion to drop opaque
	// provider-bound state (e.g. Responses encrypted_content) and best-effort
	// server-side directives (e.g. Messages context_management) instead of
	// rejecting the request. Applies to every model on the channel.
	AllowLossyConversion bool                              `json:"allow_lossy_conversion,omitempty"`
	SelectionMode        string                            `json:"selection_mode,omitempty"`
	ModelOverrides       []ProtocolCapabilityModelOverride `json:"model_overrides,omitempty"`
}

func (c *ProtocolCapabilities) LossyConversionAllowed() bool {
	return c != nil && c.AllowLossyConversion
}

type ProtocolCapabilityModelOverride struct {
	ModelPattern      string   `json:"model_pattern"`
	UpstreamProtocols []string `json:"upstream_protocols,omitempty"`
	AllowConversion   *bool    `json:"allow_conversion,omitempty"`
}

func (c *ProtocolCapabilities) Validate() error {
	if c == nil {
		return nil
	}
	selectionMode := c.GetSelectionMode()
	if selectionMode != ProtocolSelectionModeStrict && selectionMode != ProtocolSelectionModeAuto {
		return fmt.Errorf("protocol_capabilities.selection_mode has unsupported value %q", c.SelectionMode)
	}
	if selectionMode == ProtocolSelectionModeStrict && len(c.UpstreamProtocols) == 0 {
		return fmt.Errorf("protocol_capabilities.upstream_protocols must not be empty")
	}
	if len(c.UpstreamProtocols) > 0 {
		if err := validateProtocolCapabilityList("protocol_capabilities.upstream_protocols", c.UpstreamProtocols); err != nil {
			return err
		}
	}
	for i, override := range c.ModelOverrides {
		pattern := strings.TrimSpace(override.ModelPattern)
		if pattern == "" {
			return fmt.Errorf("protocol_capabilities.model_overrides[%d].model_pattern is required", i)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("protocol_capabilities.model_overrides[%d].model_pattern is invalid: %w", i, err)
		}
		if len(override.UpstreamProtocols) > 0 {
			if err := validateProtocolCapabilityList(
				fmt.Sprintf("protocol_capabilities.model_overrides[%d].upstream_protocols", i),
				override.UpstreamProtocols,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *ProtocolCapabilities) GetSelectionMode() string {
	if c == nil {
		return ProtocolSelectionModeStrict
	}
	selectionMode := strings.ToLower(strings.TrimSpace(c.SelectionMode))
	if selectionMode == "" {
		return ProtocolSelectionModeStrict
	}
	return selectionMode
}

func validateProtocolCapabilityList(field string, protocols []string) error {
	seen := make(map[string]struct{}, len(protocols))
	for i, protocol := range protocols {
		protocol = strings.TrimSpace(protocol)
		switch protocol {
		case ProtocolCapabilityChat, ProtocolCapabilityMessages, ProtocolCapabilityResponses, ProtocolCapabilityGemini:
		default:
			return fmt.Errorf("%s[%d] has unsupported protocol %q", field, i, protocol)
		}
		if _, exists := seen[protocol]; exists {
			return fmt.Errorf("%s contains duplicate protocol %q", field, protocol)
		}
		seen[protocol] = struct{}{}
	}
	return nil
}

func (c *ProtocolCapabilities) Resolve(modelName string) ([]string, *bool) {
	if c == nil {
		return nil, nil
	}
	protocols := append([]string(nil), c.UpstreamProtocols...)
	allowConversion := c.AllowConversion
	for _, override := range c.ModelOverrides {
		pattern := strings.TrimSpace(override.ModelPattern)
		matched, err := regexp.MatchString(pattern, modelName)
		if err != nil || !matched {
			continue
		}
		if len(override.UpstreamProtocols) > 0 {
			protocols = append(protocols[:0], override.UpstreamProtocols...)
		}
		if override.AllowConversion != nil {
			allowConversion = override.AllowConversion
		}
		break
	}
	return protocols, allowConversion
}

func (s *ChannelOtherSettings) IsOpenRouterEnterprise() bool {
	if s == nil || s.OpenRouterEnterprise == nil {
		return false
	}
	return *s.OpenRouterEnterprise
}

// ValidateToolLossPolicy validates the channel-level request-phase tool-loss
// policy. Empty keeps the default allow policy.
func (s *ChannelOtherSettings) ValidateToolLossPolicy() error {
	if s == nil {
		return nil
	}
	switch strings.TrimSpace(s.ToolLossPolicy) {
	case "", string(types.ConversionLossPolicyAllow), string(types.ConversionLossPolicySafe), string(types.ConversionLossPolicyStrict):
		return nil
	default:
		return fmt.Errorf("invalid tool_loss_policy: %s", s.ToolLossPolicy)
	}
}

const (
	AdvancedCustomConverterSGLangRerank                = "jina_rerank_to_sglang"
	advancedCustomConverterNone                        = "none"
	advancedCustomConverterClaudeMessagesToOpenAIChat  = "anthropic_messages_to_openai_chat_completions"
	advancedCustomConverterClaudeMessagesToResponses   = "claude_messages_to_openai_responses"
	advancedCustomConverterOpenAIChatToClaudeMessages  = "openai_chat_completions_to_anthropic_messages"
	advancedCustomConverterOpenAIChatToOpenAIResponses = "openai_chat_completions_to_openai_responses"
	advancedCustomConverterOpenAIResponsesToOpenAIChat = "openai_responses_to_openai_chat_completions"
	advancedCustomConverterOpenAIResponsesToClaude     = "openai_responses_to_claude_messages"
	advancedCustomConverterOpenAIResponsesToGemini     = "openai_responses_to_gemini_generate_content"
	advancedCustomConverterGeminiContentToOpenAIChat   = "gemini_generate_content_to_openai_chat_completions"
	advancedCustomConverterOpenAIChatToGeminiContent   = "openai_chat_completions_to_gemini_generate_content"
	// Same values as relayconvert.ConverterClaudeMessagesToOpenAIResponses,
	// relayconvert.ConverterGeminiContentToOpenAIResponses and
	// relayconvert.ConverterOpenAIResponsesToClaudeMessages.
	advancedCustomConverterClaudeMessagesToOpenAIResponses = "claude_messages_to_openai_responses"
	advancedCustomConverterGeminiContentToOpenAIResponses  = "gemini_generate_content_to_openai_responses"
	advancedCustomConverterOpenAIResponsesToClaudeMessages = "openai_responses_to_claude_messages"
)

const (
	AdvancedCustomAuthTypeNone   = "none"
	AdvancedCustomAuthTypeHeader = "header"
	AdvancedCustomAuthTypeQuery  = "query"
)

type AdvancedCustomConfig struct {
	Routes []AdvancedCustomRoute `json:"advanced_routes,omitempty"`
}

type AdvancedCustomRoute struct {
	IncomingPath   string `json:"incoming_path,omitempty"`
	UpstreamPath   string `json:"upstream_path,omitempty"`
	TargetProtocol string `json:"target_protocol,omitempty"`
	// Converter is read only for importing configurations written before policy v1.
	Converter              string                   `json:"converter,omitempty"`
	Models                 []string                 `json:"models,omitempty"`
	Auth                   *AdvancedCustomRouteAuth `json:"auth,omitempty"`
	PassThroughBodyEnabled bool                     `json:"pass_through_body_enabled,omitempty"`
}

func (r AdvancedCustomRoute) ResolveTarget() (relayconvert.Protocol, error) {
	if strings.TrimSpace(r.Converter) == AdvancedCustomConverterSGLangRerank {
		source, _ := relayconvert.DetectOperation(r.IncomingPath)
		return source.Protocol, nil
	}
	return relayconvert.ResolveTarget(r.IncomingPath, r.TargetProtocol, r.Converter)
}

// SupportsPassThroughBody reports whether a route keeps the incoming protocol.
func (r AdvancedCustomRoute) SupportsPassThroughBody() bool {
	if r.Converter == AdvancedCustomConverterSGLangRerank {
		return true
	}
	target, err := r.ResolveTarget()
	source, _ := relayconvert.DetectOperation(r.IncomingPath)
	return err == nil && target == source.Protocol
}

type AdvancedCustomRouteAuth struct {
	Type  string `json:"type,omitempty"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
}

const (
	advancedCustomModelPlaceholder = "{model}"
	advancedCustomModelRegexPrefix = "re:"
)

const (
	advancedCustomEndpointPathOpenAIChat             = "/v1/chat/completions"
	advancedCustomEndpointPathOpenAIResponses        = "/v1/responses"
	advancedCustomEndpointPathOpenAIResponsesCompact = "/v1/responses/compact"
	advancedCustomEndpointPathOpenAIAlphaSearch      = "/v1/alpha/search"
	advancedCustomEndpointPathDeepSeekToolsSearch    = "/v1/tools/search"
	advancedCustomEndpointPathDeepSeekToolsFetch     = "/v1/tools/fetch"
	advancedCustomEndpointPathClaudeMessages         = "/v1/messages"
	advancedCustomEndpointPathJinaRerank             = "/v1/rerank"
	advancedCustomEndpointPathImageGeneration        = "/v1/images/generations"
	advancedCustomEndpointPathEmbeddings             = "/v1/embeddings"
)

const (
	// AdvancedCustomModelListPath identifies the optional OpenAI Models discovery route.
	AdvancedCustomModelListPath = "/v1/models"
	// AdvancedCustomBalancePath identifies the optional balance lookup route used by channel management.
	AdvancedCustomBalancePath = "/v1/dashboard/billing/credit_grants"
)

// AcceptsModel reports whether the route's Models list admits model, as
// MatchPathForModel matches it; an empty list admits every model.
func (r AdvancedCustomRoute) AcceptsModel(model string) bool {
	return matchAdvancedCustomRouteModel(r.Models, strings.TrimSpace(model))
}

// IsNative reports whether the route forwards requests without protocol
// conversion. Validate normalizes an empty converter to none, but callers may
// see configurations that were never saved.
func (r AdvancedCustomRoute) IsNative() bool {
	return r.Converter != AdvancedCustomConverterSGLangRerank && r.SupportsPassThroughBody()
}

// MatchPath returns the first route whose IncomingPath matches requestPath.
// Matching mirrors the relay adaptor: exact match, {model} placeholder, and
// :generateContent <-> :streamGenerateContent equivalence.
func (c *AdvancedCustomConfig) MatchPath(requestPath string) (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if matchAdvancedCustomIncomingPath(strings.TrimSpace(route.IncomingPath), requestPath) {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// MatchPathForModel returns the first route whose IncomingPath and Models match.
// An empty Models list is a catch-all fallback for that incoming path.
func (c *AdvancedCustomConfig) MatchPathForModel(requestPath string, model string) (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	model = strings.TrimSpace(model)
	for _, route := range c.Routes {
		if matchAdvancedCustomIncomingPath(strings.TrimSpace(route.IncomingPath), requestPath) &&
			matchAdvancedCustomRouteModel(route.Models, model) {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// ModelListRoute returns the explicitly configured OpenAI Models discovery route.
// Template routes that merely happen to match /v1/models are not discovery routes.
func (c *AdvancedCustomConfig) ModelListRoute() (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if strings.TrimSpace(route.IncomingPath) == AdvancedCustomModelListPath {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// BalanceRoute returns the explicitly configured channel-management balance route.
func (c *AdvancedCustomConfig) BalanceRoute() (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if strings.TrimSpace(route.IncomingPath) == AdvancedCustomBalancePath {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// SupportsPath reports whether any route matches requestPath.
func (c *AdvancedCustomConfig) SupportsPath(requestPath string) bool {
	_, ok := c.MatchPath(requestPath)
	return ok
}

// SupportsPathForModel reports whether any route matches requestPath and model.
func (c *AdvancedCustomConfig) SupportsPathForModel(requestPath string, model string) bool {
	_, ok := c.MatchPathForModel(requestPath, model)
	return ok
}

func (c *AdvancedCustomConfig) SupportedEndpointTypesForModel(model string) []types.EndpointType {
	if c == nil {
		return nil
	}
	model = strings.TrimSpace(model)
	endpoints := make([]types.EndpointType, 0, len(c.Routes))
	seen := make(map[types.EndpointType]struct{}, len(c.Routes))
	for _, route := range c.Routes {
		if !matchAdvancedCustomRouteModel(route.Models, model) {
			continue
		}
		endpointType, ok := advancedCustomEndpointTypeFromIncomingPath(strings.TrimSpace(route.IncomingPath))
		if !ok {
			continue
		}
		if _, exists := seen[endpointType]; exists {
			continue
		}
		seen[endpointType] = struct{}{}
		endpoints = append(endpoints, endpointType)
	}
	return endpoints
}

func advancedCustomEndpointTypeFromIncomingPath(incomingPath string) (types.EndpointType, bool) {
	switch incomingPath {
	case advancedCustomEndpointPathOpenAIChat:
		return types.EndpointTypeOpenAI, true
	case advancedCustomEndpointPathOpenAIResponses:
		return types.EndpointTypeOpenAIResponse, true
	case advancedCustomEndpointPathOpenAIResponsesCompact:
		return types.EndpointTypeOpenAIResponseCompact, true
	case advancedCustomEndpointPathOpenAIAlphaSearch:
		return types.EndpointTypeOpenAIAlphaSearch, true
	case advancedCustomEndpointPathDeepSeekToolsSearch:
		return types.EndpointTypeDeepSeekToolsSearch, true
	case advancedCustomEndpointPathDeepSeekToolsFetch:
		return types.EndpointTypeDeepSeekToolsFetch, true
	case advancedCustomEndpointPathClaudeMessages:
		return types.EndpointTypeAnthropic, true
	case advancedCustomEndpointPathJinaRerank:
		return types.EndpointTypeJinaRerank, true
	case advancedCustomEndpointPathImageGeneration:
		return types.EndpointTypeImageGeneration, true
	case advancedCustomEndpointPathEmbeddings:
		return types.EndpointTypeEmbeddings, true
	default:
		if isAdvancedCustomGeminiIncomingPath(incomingPath) {
			return types.EndpointTypeGemini, true
		}
		return "", false
	}
}

func isAdvancedCustomGeminiIncomingPath(incomingPath string) bool {
	if !strings.HasPrefix(incomingPath, "/v1beta/models/") {
		return false
	}
	return strings.Contains(incomingPath, ":generateContent") || strings.Contains(incomingPath, ":streamGenerateContent")
}

func matchAdvancedCustomRouteModel(models []string, model string) bool {
	normalizedModels := normalizeAdvancedCustomRouteModels(models)
	if len(normalizedModels) == 0 {
		return true
	}
	for _, allowedModel := range normalizedModels {
		if matchAdvancedCustomRouteModelRule(allowedModel, model) {
			return true
		}
	}
	return false
}

// advancedCustomModelRegexCache caches compiled route model patterns. Route model
// matching runs on the request hot path (distributor affinity, ability filtering,
// channel cache filtering, adaptor resolve), so patterns must not be recompiled per
// request. Invalid patterns are cached as nil to avoid recompiling them as well.
const advancedCustomModelRegexCacheMaxEntries = 4096

var advancedCustomModelRegexCache = boundedmap.New[string, *regexp.Regexp](advancedCustomModelRegexCacheMaxEntries) // nil values cache invalid patterns

func compileAdvancedCustomModelRegex(pattern string) *regexp.Regexp {
	if cached, ok := advancedCustomModelRegexCache.Load(pattern); ok {
		return cached
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = nil
	}
	advancedCustomModelRegexCache.Store(pattern, re)
	return re
}

func matchAdvancedCustomRouteModelRule(rule string, model string) bool {
	if !strings.HasPrefix(rule, advancedCustomModelRegexPrefix) {
		return rule == model
	}
	pattern := strings.TrimPrefix(rule, advancedCustomModelRegexPrefix)
	if pattern == "" {
		return false
	}
	re := compileAdvancedCustomModelRegex(pattern)
	return re != nil && re.MatchString(model)
}

func matchAdvancedCustomIncomingPath(configuredPath string, requestPath string) bool {
	if matchAdvancedCustomIncomingPathTemplate(configuredPath, requestPath) {
		return true
	}
	if strings.Contains(configuredPath, ":generateContent") {
		streamPath := strings.Replace(configuredPath, ":generateContent", ":streamGenerateContent", 1)
		return matchAdvancedCustomIncomingPathTemplate(streamPath, requestPath)
	}
	return false
}

func matchAdvancedCustomIncomingPathTemplate(configuredPath string, requestPath string) bool {
	if !strings.Contains(configuredPath, advancedCustomModelPlaceholder) {
		return configuredPath == requestPath
	}

	parts := strings.Split(configuredPath, advancedCustomModelPlaceholder)
	if len(parts) != 2 {
		return false
	}
	if !strings.HasPrefix(requestPath, parts[0]) || !strings.HasSuffix(requestPath, parts[1]) {
		return false
	}

	model := strings.TrimSuffix(strings.TrimPrefix(requestPath, parts[0]), parts[1])
	return model != "" && !strings.Contains(model, "/")
}

func IsAdvancedCustomConverterAllowed(converter string) bool {
	if converter == "" || converter == relayconvert.ConverterNone || converter == AdvancedCustomConverterSGLangRerank {
		return true
	}
	switch converter {
	case advancedCustomConverterNone,
		advancedCustomConverterClaudeMessagesToOpenAIChat,
		advancedCustomConverterOpenAIChatToClaudeMessages,
		advancedCustomConverterOpenAIChatToOpenAIResponses,
		advancedCustomConverterOpenAIResponsesToOpenAIChat,
		advancedCustomConverterOpenAIResponsesToGemini,
		advancedCustomConverterOpenAIResponsesToClaudeMessages,
		advancedCustomConverterGeminiContentToOpenAIChat,
		advancedCustomConverterOpenAIChatToGeminiContent,
		advancedCustomConverterClaudeMessagesToOpenAIResponses,
		advancedCustomConverterGeminiContentToOpenAIResponses:
		return true
	}
	_, ok := relayconvert.LookupTextConverter(converter)
	return ok
}

func (c *AdvancedCustomConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("advanced_custom is required")
	}
	if len(c.Routes) == 0 {
		return fmt.Errorf("advanced_custom requires at least one route")
	}

	paths := make(map[string]*advancedCustomPathModelState, len(c.Routes))
	modelListRouteIndex := -1
	balanceRouteIndex := -1
	for i := range c.Routes {
		route := c.Routes[i]
		route.IncomingPath = strings.TrimSpace(route.IncomingPath)
		upstreamPath := strings.TrimSpace(route.UpstreamPath)
		route.Converter = strings.TrimSpace(route.Converter)
		if route.Converter == "" {
			route.Converter = advancedCustomConverterNone
		}

		if route.IncomingPath == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path is required", i)
		}
		if !strings.HasPrefix(route.IncomingPath, "/") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path must start with /", i)
		}
		if strings.Contains(route.IncomingPath, "?") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path must not include query", i)
		}
		if route.IncomingPath == AdvancedCustomModelListPath || route.IncomingPath == AdvancedCustomBalancePath {
			managementRouteName := route.IncomingPath
			previousIndex := modelListRouteIndex
			if route.IncomingPath == AdvancedCustomBalancePath {
				previousIndex = balanceRouteIndex
			}
			if previousIndex >= 0 {
				return fmt.Errorf("advanced_custom.advanced_routes[%d] duplicates the %s route at advanced_routes[%d]", i, managementRouteName, previousIndex)
			}
			if route.IncomingPath == AdvancedCustomModelListPath {
				modelListRouteIndex = i
			} else {
				balanceRouteIndex = i
			}
			if len(normalizeAdvancedCustomRouteModels(route.Models)) > 0 {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].models must be empty for %s", i, managementRouteName)
			}
			if route.Converter != advancedCustomConverterNone {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].converter must be none for %s", i, managementRouteName)
			}
			if strings.Contains(upstreamPath, advancedCustomModelPlaceholder) {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must not contain %s for %s", i, advancedCustomModelPlaceholder, managementRouteName)
			}
			if route.PassThroughBodyEnabled {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].pass_through_body_enabled must be false for %s", i, managementRouteName)
			}
		}
		if err := validateAdvancedCustomRouteModels(i, route.IncomingPath, route.Models, paths); err != nil {
			return err
		}

		if upstreamPath == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path is required", i)
		}
		if err := validateAdvancedCustomUpstreamTarget(i, upstreamPath); err != nil {
			return err
		}

		if !IsAdvancedCustomConverterAllowed(route.Converter) {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].converter is not registered: %s", i, route.Converter)
		}
		if err := validateAdvancedCustomConverterPath(i, route.IncomingPath, route.Converter); err != nil {
			return err
		}
		if _, err := route.ResolveTarget(); err != nil {
			return fmt.Errorf("advanced_custom.advanced_routes[%d]: %w", i, err)
		}
		if route.PassThroughBodyEnabled && !route.SupportsPassThroughBody() {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].pass_through_body_enabled requires converter none: %s", i, route.Converter)
		}
		if err := validateAdvancedCustomRouteAuth(i, route.Auth); err != nil {
			return err
		}
	}

	return nil
}

type advancedCustomPathModelState struct {
	catchAllIndex int
	modelIndexes  map[string]int
}

func validateAdvancedCustomRouteModels(index int, incomingPath string, models []string, paths map[string]*advancedCustomPathModelState) error {
	state := paths[incomingPath]
	if state == nil {
		state = &advancedCustomPathModelState{
			catchAllIndex: -1,
			modelIndexes:  make(map[string]int),
		}
		paths[incomingPath] = state
	}

	normalizedModels := normalizeAdvancedCustomRouteModels(models)
	if len(normalizedModels) == 0 {
		if state.catchAllIndex >= 0 {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models catch-all already exists for incoming_path: %s", index, incomingPath)
		}
		state.catchAllIndex = index
		return nil
	}

	if state.catchAllIndex >= 0 {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models catch-all route must be last for incoming_path: %s", index, incomingPath)
	}

	seenInRoute := make(map[string]struct{}, len(normalizedModels))
	for _, model := range normalizedModels {
		if err := validateAdvancedCustomRouteModelRule(index, incomingPath, model); err != nil {
			return err
		}
		if _, exists := seenInRoute[model]; exists {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models contains duplicate model for incoming_path %s: %s", index, incomingPath, model)
		}
		seenInRoute[model] = struct{}{}
		if existingIndex, exists := state.modelIndexes[model]; exists {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models overlaps with advanced_routes[%d] for incoming_path %s: %s", index, existingIndex, incomingPath, model)
		}
		state.modelIndexes[model] = index
	}
	return nil
}

func validateAdvancedCustomRouteModelRule(index int, incomingPath string, model string) error {
	if !strings.HasPrefix(model, advancedCustomModelRegexPrefix) {
		return nil
	}
	pattern := strings.TrimPrefix(model, advancedCustomModelRegexPrefix)
	if pattern == "" {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models regex is empty for incoming_path %s: %s", index, incomingPath, model)
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models regex is invalid for incoming_path %s: %s", index, incomingPath, model)
	}
	return nil
}

func normalizeAdvancedCustomRouteModels(models []string) []string {
	if len(models) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model != "" {
			normalized = append(normalized, model)
		}
	}
	return normalized
}

func validateAdvancedCustomUpstreamTarget(index int, upstreamPath string) error {
	if strings.HasPrefix(upstreamPath, "/") {
		if strings.HasPrefix(upstreamPath, "//") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must be a full URL or a path starting with /", index)
		}
		return nil
	}

	parsedURL, err := url.Parse(upstreamPath)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must be a full URL or a path starting with /", index)
	}
	if !strings.EqualFold(parsedURL.Scheme, "http") && !strings.EqualFold(parsedURL.Scheme, "https") {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must use http or https", index)
	}
	return nil
}

func validateAdvancedCustomConverterPath(index int, incomingPath string, converter string) error {
	if converter == AdvancedCustomConverterSGLangRerank && (incomingPath == "/v1/rerank" || incomingPath == "/rerank") {
		return nil
	}
	if incomingPath == advancedCustomEndpointPathOpenAIAlphaSearch {
		if converter == advancedCustomConverterNone {
			return nil
		}
		return fmt.Errorf("advanced_custom.advanced_routes[%d].converter does not match incoming_path: %s", index, converter)
	}
	switch converter {
	case advancedCustomConverterNone:
		return nil
	case advancedCustomConverterClaudeMessagesToOpenAIChat,
		advancedCustomConverterClaudeMessagesToResponses:
		if incomingPath == "/v1/messages" {
			return nil
		}
	case advancedCustomConverterOpenAIChatToClaudeMessages,
		advancedCustomConverterOpenAIChatToOpenAIResponses,
		advancedCustomConverterOpenAIChatToGeminiContent:
		if incomingPath == "/v1/chat/completions" {
			return nil
		}
	case advancedCustomConverterOpenAIResponsesToOpenAIChat,
		advancedCustomConverterOpenAIResponsesToGemini,
		advancedCustomConverterOpenAIResponsesToClaudeMessages:
		if incomingPath == "/v1/responses" {
			return nil
		}
	case advancedCustomConverterGeminiContentToOpenAIChat,
		advancedCustomConverterGeminiContentToOpenAIResponses:
		if strings.Contains(incomingPath, ":generateContent") || strings.Contains(incomingPath, ":streamGenerateContent") {
			return nil
		}
	}
	return fmt.Errorf("advanced_custom.advanced_routes[%d].converter does not match incoming_path: %s", index, converter)
}

func validateAdvancedCustomRouteAuth(index int, auth *AdvancedCustomRouteAuth) error {
	if auth == nil {
		return nil
	}
	authType := strings.TrimSpace(auth.Type)
	switch authType {
	case AdvancedCustomAuthTypeNone:
		return nil
	case AdvancedCustomAuthTypeHeader, AdvancedCustomAuthTypeQuery:
		if strings.TrimSpace(auth.Name) == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.name is required", index)
		}
		if strings.TrimSpace(auth.Value) == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.value is required", index)
		}
		return nil
	default:
		return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.type is invalid: %s", index, auth.Type)
	}
}
