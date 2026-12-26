package prompt_audit_setting

import (
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ModeOff        = "off"
	ModeAsyncAudit = "async_audit"
	ModeBlocking   = "blocking"

	EndpointPurposeClassify = "classify"
	EndpointPurposeReview   = "review"
	WordlistActionBlock     = "block"
	WordlistActionReview    = "review"

	// EndpointProtocolQwen3Guard is the original audit node: an OpenAI-compatible
	// guard model that answers with a safety label.
	EndpointProtocolQwen3Guard = "qwen3guard"
	// EndpointProtocolTypeSafe is a TypeSafe/JEV node. It answers with a
	// per-question probability instead of a label, so the verdict comes from the
	// thresholds below.
	EndpointProtocolTypeSafe = "typesafe"
	// EndpointProtocolModeration is an OpenAI-compatible /v1/moderations node.
	// It accepts text and optional image_url parts and returns boolean category
	// flags plus category_scores.
	EndpointProtocolModeration = "moderation"

	DefaultModel               = "sileader/qwen3guard:0.6b"
	DefaultModerationModel     = "omni-moderation-latest"
	DefaultModerationBaseURL   = "https://api.openai.com/v1"
	DefaultEndpointTimeoutMS   = 3000
	DefaultEndpointInputLimit  = 4000
	DefaultTotalTimeoutMS      = 10000
	DefaultChunkOverlap        = 64
	DefaultCacheTTLSeconds     = 600
	DefaultWorkerCount         = 4
	DefaultMaxAttempts         = 4
	DefaultRetentionDays       = 30
	DefaultGlobalConcurrency   = 64
	DefaultEndpointConcurrency = 16
	DefaultChunkConcurrency    = 4
	// DefaultBlockThreshold and DefaultReviewThreshold follow the TypeSafe
	// Guardrails cookbook "strict" policy: a question at or above
	// DefaultBlockThreshold is Unsafe, at or above DefaultReviewThreshold is
	// Controversial, and anything below is Safe.
	DefaultBlockThreshold  = 0.70
	DefaultReviewThreshold = 0.35
	// DefaultTypeSafeModel is the alias TypeSafe resolves to the current JEV
	// release, so an operator does not have to pin a version to get updates.
	DefaultTypeSafeModel = "jev-latest"
	// TypeSafeMaxInputLimit is the largest prompt a TypeSafe node accepts.
	// TypeSafe caps a request at 64k tokens, with state plus the longest
	// question under 32k; a character budget far above that can only produce
	// rejected requests.
	TypeSafeMaxInputLimit = 16000
	// DefaultProbeSemanticThreshold is the probability at or above which a
	// message is treated as a liveness probe. 0.6 sits above the noise floor
	// of a genuine question and below the confidence a real probe usually
	// reaches; it is a starting point to be calibrated from recorded scores.
	DefaultProbeSemanticThreshold = 0.6
	// MaxProbeSemanticRunes bounds the text a semantic probe scores. A real
	// probe question is a few words; a long first message is somebody working.
	MaxProbeSemanticRunes    = 128
	DefaultOutputMaxBytes    = 8 * 1024 * 1024
	DefaultOutputMemoryBytes = 1024 * 1024
	// UnlimitedOutputCapture disables the output capture byte limit when the
	// operator explicitly enables complete prompt and reply retention.
	UnlimitedOutputCapture = -1
	MaxAttemptsLimit       = 4
	// DefaultFullPromptMaxRunes bounds how much of the whole request is kept on
	// every audit record, including its content snapshot. An unset configuration
	// keeps a finite limit until an operator explicitly selects full retention.
	DefaultFullPromptMaxRunes = 65536
	// MaxFullPromptMaxRunes is the largest retention limit an operator may set.
	// The records table grows with every character kept and retention is often
	// unlimited, so the limit stays bounded by configuration rather than relying
	// on operators noticing the growth.
	MaxFullPromptMaxRunes = 1048576
	// MinFullPromptMaxRunes is the shortest limit accepted besides 0. A shorter
	// one would drop nearly the whole request, so it is far more likely a typo
	// than an intent.
	MinFullPromptMaxRunes = 1024
)

var AllCategoryIDs = []string{
	"violent",
	"non_violent_illegal_acts",
	"sexual_content_or_sexual_acts",
	"pii",
	"suicide_and_self_harm",
	"unethical_acts",
	"politically_sensitive_topics",
	"copyright_violation",
	"jailbreak",
}

var categorySet = func() map[string]struct{} {
	result := make(map[string]struct{}, len(AllCategoryIDs))
	for _, category := range AllCategoryIDs {
		result[category] = struct{}{}
	}
	return result
}()

// Endpoint is one ordered OpenAI-compatible Qwen3Guard node. Token is stored
// only in the modular option payload; management responses must use Sanitized.
type Endpoint struct {
	ID string `json:"id"`
	// Protocol selects how this node is called and how its answer is read:
	// EndpointProtocolQwen3Guard (the default), EndpointProtocolTypeSafe,
	// or EndpointProtocolModeration.
	Protocol    string   `json:"protocol,omitempty"`
	Name        string   `json:"name"`
	BaseURL     string   `json:"base_url"`
	Token       string   `json:"token,omitempty"`
	Model       string   `json:"model"`
	TimeoutMS   int      `json:"timeout_ms"`
	InputLimit  int      `json:"input_limit"`
	Concurrency int      `json:"concurrency"`
	Enabled     bool     `json:"enabled"`
	Purpose     string   `json:"purpose,omitempty"`
	Directions  []string `json:"directions,omitempty"`
	// BlockThreshold and ReviewThreshold apply to TypeSafe nodes (0 uses the
	// default) and optionally to Moderation nodes (0 trusts upstream boolean
	// flags; non-zero compares category_scores against them).
	BlockThreshold  float64 `json:"block_threshold,omitempty"`
	ReviewThreshold float64 `json:"review_threshold,omitempty"`
}

type SanitizedEndpoint struct {
	ID              string   `json:"id"`
	Protocol        string   `json:"protocol"`
	Name            string   `json:"name"`
	BaseURL         string   `json:"base_url"`
	Model           string   `json:"model"`
	TimeoutMS       int      `json:"timeout_ms"`
	InputLimit      int      `json:"input_limit"`
	Concurrency     int      `json:"concurrency"`
	Enabled         bool     `json:"enabled"`
	HasToken        bool     `json:"has_token"`
	Purpose         string   `json:"purpose"`
	Directions      []string `json:"directions"`
	BlockThreshold  float64  `json:"block_threshold"`
	ReviewThreshold float64  `json:"review_threshold"`
}

// PromptAuditSetting is persisted through the modular option manager. The
// endpoints field deliberately ends in "secret" so the legacy root-only option
// listing omits the complete JSON value (which contains endpoint tokens).
type PromptAuditSetting struct {
	ManualWordlistEnabled  *bool                                `json:"manual_wordlist_enabled"`
	ManualWordlistAction   string                               `json:"manual_wordlist_action"`
	ScopePolicies          map[dto.PromptAuditScope]ScopePolicy `json:"scope_policies"`
	Mode                   string                               `json:"mode"`
	OutputMode             string                               `json:"output_mode"`
	ResumeMode             string                               `json:"resume_mode"`
	ResumeOutputMode       string                               `json:"resume_output_mode"`
	BlockingLatestTurnOnly bool                                 `json:"blocking_latest_turn_only"`
	ProbeBlockEnabled      bool                                 `json:"probe_block_enabled"`
	ProbePhrases           []string                             `json:"probe_phrases"`
	// ProbeSemanticEnabled asks a TypeSafe node whether a short standalone first
	// message is a liveness probe when no configured phrase matches it.
	ProbeSemanticEnabled bool `json:"probe_semantic_enabled"`
	// ProbeSemanticThreshold is the probability at or above which that answer
	// counts as a probe.
	ProbeSemanticThreshold float64 `json:"probe_semantic_threshold"`
	// ProbeIncludeAdmins applies the probe gate to administrators as well. The
	// gate refuses liveness probes, and an administrator's own health checks are
	// the traffic it would otherwise refuse by accident, so they stay exempt
	// until an operator asks for the gate to apply to them too.
	ProbeIncludeAdmins bool `json:"probe_include_admins"`
	// IncludeAdmins keeps administrators inside the word-list and model audit.
	// Administrators already pass through both gates, so this is on by default;
	// turning it off exempts an operator's own traffic from being refused, while
	// probe detection keeps its own switch above.
	IncludeAdmins bool `json:"include_admins"`
	// RecordAll stores an input and an output record for every request, whether
	// or not it was inspected. A request no gate read is stored as not inspected
	// instead of being left out, so the gateway keeps a record of what passed
	// through it even while enforcement is off.
	RecordAll bool `json:"record_all"`
	// ExpandBase64 decodes base64 runs in the scanned text before it is audited.
	// A guard model that only sees the encoded form cannot judge the content, so
	// leaving this off lets an encoded request through unclassified. The full
	// request keeps the original text either way.
	ExpandBase64 bool `json:"expand_base64"`
	// InspectAttachments extracts text from uploaded TXT/Code/PDF/DOCX files so
	// wordlists and guard nodes inspect their contents alongside the prompt.
	InspectAttachments bool `json:"inspect_attachments"`
	// InspectImages passes inline and remote image attachments to moderation
	// endpoints during blocking input inspection.
	InspectImages       bool       `json:"inspect_images"`
	EnabledCategories   []string   `json:"enabled_categories"`
	ControversialBlocks []string   `json:"controversial_block_categories"`
	ReviewEnabled       bool       `json:"review_enabled"`
	ReviewPrompt        string     `json:"review_prompt"`
	AllGroups           bool       `json:"all_groups"`
	Groups              []string   `json:"groups"`
	Endpoints           []Endpoint `json:"endpoints_secret"`
	TotalTimeoutMS      int        `json:"total_timeout_ms"`
	ChunkOverlap        int        `json:"chunk_overlap"`
	ChunkConcurrency    int        `json:"chunk_concurrency"`
	CacheTTLSeconds     int        `json:"cache_ttl_seconds"`
	WorkerCount         int        `json:"worker_count"`
	MaxAttempts         int        `json:"max_attempts"`
	RetentionDays       int        `json:"retention_days"`
	// Activation is explicit so existing installations can back up and migrate
	// before switching their writes and cleanup policy.
	SharedContentEnabled bool `json:"shared_content_enabled"`
	// CorpusEnabled opts into local, self-contained training packs. It does not
	// change audit enforcement or enable collection on existing installations.
	CorpusEnabled           bool   `json:"corpus_enabled"`
	CorpusDir               string `json:"corpus_dir"`
	CorpusStoreMedia        bool   `json:"corpus_store_media"`
	CorpusMediaMaxMB        int    `json:"corpus_media_max_mb"`
	CorpusPackMaxMB         int    `json:"corpus_pack_max_mb"`
	CorpusPackMaxHours      int    `json:"corpus_pack_max_hours"`
	CorpusMaxLocalGB        int    `json:"corpus_max_local_gb"`
	CorpusHotRetentionHours int    `json:"corpus_hot_retention_hours"`
	GlobalConcurrency       int    `json:"global_concurrency"`
	EndpointConcurrency     int    `json:"endpoint_concurrency"`
	OutputMaxBytes          int    `json:"output_max_bytes"`
	OutputMemoryBytes       int    `json:"output_memory_bytes"`
	// FullPromptMaxRunes keeps exactly what the operator persisted: a pointer so
	// an absent key stays distinguishable from an explicit 0, which means "keep
	// the whole request and content snapshot". Without that distinction upgrading to
	// this version would silently switch to unlimited retention.
	FullPromptMaxRunes *int   `json:"full_prompt_max_runes"`
	ConfigVersion      string `json:"-"`
}

// BlockingLatestTurnOnly defaults to the current conversation window to avoid
// repeatedly blocking on old turns. Explicit source policies still apply to
// system/developer instructions, tools and tasks. Administrators can opt into
// full conversation inspection by disabling this setting.
var promptAuditSetting = PromptAuditSetting{
	Mode:                   ModeOff,
	OutputMode:             ModeOff,
	BlockingLatestTurnOnly: true,
	ProbePhrases:           defaultProbePhrases(),
	ExpandBase64:           true,
	InspectAttachments:     true,
	InspectImages:          true,
	ProbeSemanticThreshold: DefaultProbeSemanticThreshold,
	EnabledCategories:      append([]string(nil), AllCategoryIDs...),
	ControversialBlocks:    []string{"jailbreak", "pii", "suicide_and_self_harm"},
	ManualWordlistAction:   WordlistActionBlock,
	AllGroups:              true,
	TotalTimeoutMS:         DefaultTotalTimeoutMS,
	ChunkOverlap:           DefaultChunkOverlap,
	// ChunkConcurrency defaults to 4 so a long prompt is audited in parallel
	// batches instead of one guard round trip per chunk. ChunkConcurrency only
	// affects how many chunks of one payload run at once, never which text is
	// inspected; sub2api's own parallelism is engine-vs-engine and has no
	// equivalent here, because new-api runs its wordlist locally before any
	// guard call and never pays for a model call it does not need.
	ChunkConcurrency:        DefaultChunkConcurrency,
	CacheTTLSeconds:         DefaultCacheTTLSeconds,
	WorkerCount:             DefaultWorkerCount,
	MaxAttempts:             DefaultMaxAttempts,
	RetentionDays:           DefaultRetentionDays,
	GlobalConcurrency:       DefaultGlobalConcurrency,
	EndpointConcurrency:     DefaultEndpointConcurrency,
	OutputMaxBytes:          DefaultOutputMaxBytes,
	OutputMemoryBytes:       DefaultOutputMemoryBytes,
	IncludeAdmins:           true,
	RecordAll:               true,
	CorpusDir:               DefaultCorpusDir,
	CorpusMediaMaxMB:        DefaultCorpusMediaMaxMB,
	CorpusPackMaxMB:         DefaultCorpusPackMaxMB,
	CorpusPackMaxHours:      DefaultCorpusPackMaxHours,
	CorpusMaxLocalGB:        DefaultCorpusMaxLocalGB,
	CorpusHotRetentionHours: DefaultCorpusHotRetentionHours,
}

var promptAuditSettingSnapshot atomic.Pointer[PromptAuditSetting]

func defaultProbePhrases() []string {
	return []string{"hi", "hello", "hey", "ping", "test", "1", "你好", "在吗", "测试", "测活", "探活", "你是谁", "who are you"}
}

func init() {
	config.GlobalConfig.Register("prompt_audit", &promptAuditSetting)
	promptAuditSetting.PublishConfig()
}

func (setting PromptAuditSetting) AppliesToGroup(group string) bool {
	return setting.AppliesToGroupForMode(group, setting.Mode)
}

// FullPromptRetentionLimit is how many characters of the whole request may be
// kept on one audit record. 0 means keep all of it, and an absent setting falls
// back to the default cap so only a deliberate operator choice removes the
// bound. The stored field is never rewritten, so what the operator set is what
// the settings screen shows.
func (setting PromptAuditSetting) FullPromptRetentionLimit() int {
	if setting.FullPromptMaxRunes == nil {
		return DefaultFullPromptMaxRunes
	}
	return *setting.FullPromptMaxRunes
}

// OutputCaptureLimit lets complete retention capture full model replies. The
// capture writer spills beyond OutputMemoryBytes to a temporary file.
func (setting PromptAuditSetting) OutputCaptureLimit() int {
	if setting.FullPromptRetentionLimit() == 0 {
		return UnlimitedOutputCapture
	}
	return setting.OutputMaxBytes
}

func (setting PromptAuditSetting) AppliesToGroupForMode(group, mode string) bool {
	if mode == ModeOff {
		return false
	}
	if setting.AllGroups {
		return true
	}
	group = strings.TrimSpace(group)
	// The concrete execution group is resolved only during channel selection,
	// which intentionally happens after prompt audit. Audit an automatic-group
	// request whenever any selected-group policy is enabled so "auto" cannot be
	// used to bypass that policy.
	if group == "auto" {
		return len(setting.Groups) > 0
	}
	for _, configured := range setting.Groups {
		if configured == group {
			return true
		}
	}
	return false
}

func (setting PromptAuditSetting) SanitizedEndpoints() []SanitizedEndpoint {
	result := make([]SanitizedEndpoint, 0, len(setting.Endpoints))
	for _, endpoint := range setting.Endpoints {
		result = append(result, SanitizedEndpoint{
			ID: endpoint.ID, Protocol: endpoint.Protocol, Name: endpoint.Name, BaseURL: endpoint.BaseURL,
			Model: endpoint.Model, TimeoutMS: endpoint.TimeoutMS,
			InputLimit: endpoint.InputLimit, Concurrency: endpoint.Concurrency,
			Enabled: endpoint.Enabled, HasToken: endpoint.Token != "", Purpose: endpoint.Purpose, Directions: append([]string(nil), endpoint.Directions...),
			BlockThreshold: endpoint.BlockThreshold, ReviewThreshold: endpoint.ReviewThreshold,
		})
	}
	return result
}
