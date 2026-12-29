package model_setting

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relaykit/match"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	DefaultProtocolBridgeStateTTLSeconds = 3600
	DefaultProtocolBridgeMaxStateTurns   = 128
	DefaultProtocolBridgeMaxStateBytes   = 4 * 1024 * 1024

	MinProtocolBridgeStateTTLSeconds = 60
	MaxProtocolBridgeStateTTLSeconds = 24 * 60 * 60
	MinProtocolBridgeMaxStateTurns   = 1
	MaxProtocolBridgeMaxStateTurns   = 512
	MinProtocolBridgeMaxStateBytes   = 64 * 1024
	MaxProtocolBridgeMaxStateBytes   = 128 * 1024 * 1024
)

type ProtocolBridgePolicy struct {
	Enabled                bool `json:"enabled"`
	DefaultAllowConversion bool `json:"default_allow_conversion"`
	StateTTLSeconds        int  `json:"state_ttl_seconds"`
	MaxStateTurns          int  `json:"max_state_turns"`
	MaxStateBytes          int  `json:"max_state_bytes"`
}

func (p ProtocolBridgePolicy) Validate() error {
	if p.StateTTLSeconds < MinProtocolBridgeStateTTLSeconds || p.StateTTLSeconds > MaxProtocolBridgeStateTTLSeconds {
		return fmt.Errorf("protocol_bridge_policy.state_ttl_seconds must be between %d and %d", MinProtocolBridgeStateTTLSeconds, MaxProtocolBridgeStateTTLSeconds)
	}
	if p.MaxStateTurns < MinProtocolBridgeMaxStateTurns || p.MaxStateTurns > MaxProtocolBridgeMaxStateTurns {
		return fmt.Errorf("protocol_bridge_policy.max_state_turns must be between %d and %d", MinProtocolBridgeMaxStateTurns, MaxProtocolBridgeMaxStateTurns)
	}
	if p.MaxStateBytes < MinProtocolBridgeMaxStateBytes || p.MaxStateBytes > MaxProtocolBridgeMaxStateBytes {
		return fmt.Errorf("protocol_bridge_policy.max_state_bytes must be between %d and %d", MinProtocolBridgeMaxStateBytes, MaxProtocolBridgeMaxStateBytes)
	}
	return nil
}

type ChatCompletionsToResponsesPolicy struct {
	Enabled       bool     `json:"enabled"`
	AllChannels   bool     `json:"all_channels"`
	ChannelIDs    []int    `json:"channel_ids,omitempty"`
	ChannelTypes  []int    `json:"channel_types,omitempty"`
	ModelPatterns []string `json:"model_patterns,omitempty"`
}

func (p ChatCompletionsToResponsesPolicy) IsChannelEnabled(channelID int, channelType int) bool {
	if !p.Enabled {
		return false
	}
	if p.AllChannels {
		return true
	}

	if channelID > 0 && len(p.ChannelIDs) > 0 && slices.Contains(p.ChannelIDs, channelID) {
		return true
	}
	if channelType > 0 && len(p.ChannelTypes) > 0 && slices.Contains(p.ChannelTypes, channelType) {
		return true
	}
	return false
}

type GlobalSettings struct {
	PassThroughRequestEnabled bool     `json:"pass_through_request_enabled"`
	ThinkingModelBlacklist    []string `json:"thinking_model_blacklist"`
	// EffortTailModelIDs lists real model IDs that sit inside the GPT/o-series
	// family whitelist but whose names already end in an effort word.
	EffortTailModelIDs               []string                         `json:"effort_tail_model_ids"`
	ChatCompletionsToResponsesPolicy ChatCompletionsToResponsesPolicy `json:"chat_completions_to_responses_policy"`
	ProtocolBridgePolicy             ProtocolBridgePolicy             `json:"protocol_bridge_policy"`
	ProtocolPolicy                   *hostdto.ProtocolPolicy          `json:"protocol_policy,omitempty"`
}

// 默认配置
var defaultOpenaiSettings = GlobalSettings{
	PassThroughRequestEnabled: false,
	ThinkingModelBlacklist: []string{
		"moonshotai/kimi-k2-thinking",
		"kimi-k2-thinking",
	},
	EffortTailModelIDs: []string{
		"gpt-5.1-codex-max",
		"qwen-image-edit-max",
		"qwen-max",
		"stable-diffusion-3-medium",
		"yi-medium",
	},
	ChatCompletionsToResponsesPolicy: ChatCompletionsToResponsesPolicy{
		Enabled:     false,
		AllChannels: true,
	},
	ProtocolBridgePolicy: ProtocolBridgePolicy{
		Enabled:                false,
		DefaultAllowConversion: false,
		StateTTLSeconds:        DefaultProtocolBridgeStateTTLSeconds,
		MaxStateTurns:          DefaultProtocolBridgeMaxStateTurns,
		MaxStateBytes:          DefaultProtocolBridgeMaxStateBytes,
	},
}

// 全局实例
var globalSettings = defaultOpenaiSettings

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("global", &globalSettings)
}

func GetGlobalSettings() *GlobalSettings {
	return &globalSettings
}

func (s *GlobalSettings) ValidateConfig() error {
	if s.ProtocolPolicy != nil {
		return s.ProtocolPolicy.Validate()
	}
	return s.ProtocolBridgePolicy.Validate()
}

func (s *GlobalSettings) EffectiveProtocolPolicy() hostdto.ProtocolPolicy {
	if s.ProtocolPolicy != nil {
		return *s.ProtocolPolicy
	}
	policy := hostdto.DefaultProtocolPolicy()
	policy.StateTTLSeconds = s.ProtocolBridgePolicy.StateTTLSeconds
	policy.MaxStateTurns = s.ProtocolBridgePolicy.MaxStateTurns
	policy.MaxStateBytes = s.ProtocolBridgePolicy.MaxStateBytes
	if s.PassThroughRequestEnabled {
		policy.RequestMode = hostdto.ProtocolRequestPassthrough
	}
	if !s.ProtocolBridgePolicy.Enabled {
		policy.StateScope = hostdto.ProtocolStateDisabled
	}
	return policy
}

var (
	thinkingBlacklistMu     sync.RWMutex
	thinkingBlacklistSource []string
	thinkingBlacklistRules  []string
)

// Check and log malformed rules once per configuration change.
func thinkingBlacklist() []string {
	entries := globalSettings.ThinkingModelBlacklist
	thinkingBlacklistMu.RLock()
	if slices.Equal(entries, thinkingBlacklistSource) {
		rules := thinkingBlacklistRules
		thinkingBlacklistMu.RUnlock()
		return rules
	}
	thinkingBlacklistMu.RUnlock()

	thinkingBlacklistMu.Lock()
	defer thinkingBlacklistMu.Unlock()
	if slices.Equal(entries, thinkingBlacklistSource) {
		return thinkingBlacklistRules
	}
	rules := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if err := match.ValidateModelRule(entry); err != nil {
			if err == match.ErrEmptyRegex {
				common.SysError(common.LogText("invalid thinking_model_blacklist regex %q: pattern is empty", entry))
			} else {
				common.SysError(common.LogText("invalid thinking_model_blacklist regex %q: %v", entry, err))
			}
			continue
		}
		rules = append(rules, entry)
	}
	thinkingBlacklistSource = slices.Clone(entries)
	thinkingBlacklistRules = rules
	return rules
}

// ShouldPreserveThinkingSuffix reports whether the full model name is exempt
// from host thinking-suffix and @-modifier parsing. Exact blacklist entries
// match the complete name; entries prefixed with re: are Go regular expressions
// matched with MatchString against the same full name.
func ShouldPreserveThinkingSuffix(modelName string) bool {
	target := strings.TrimSpace(modelName)
	return target != "" && match.ModelRule.Any(target, thinkingBlacklist())
}

// ShouldPreserveEffortTail reports whether modelName is a real model ID whose
// name already ends in an effort word. Entries match the complete name and the
// de-namespaced bare name.
func ShouldPreserveEffortTail(modelName string) bool {
	target := strings.TrimSpace(modelName)
	if target == "" {
		return false
	}
	bare := target
	if slash := strings.LastIndex(target, "/"); slash >= 0 {
		bare = target[slash+1:]
	}

	for _, entry := range globalSettings.EffortTailModelIDs {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if entry == target || entry == bare {
			return true
		}
	}
	return false
}
