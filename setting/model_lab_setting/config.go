package model_lab_setting

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/resource_modules"
)

const (
	ConfigName = "model_lab"

	ModuleDegradationKey = "degradation_test"
	ModuleFingerprintKey = "fingerprint_test"

	SuiteDegradation = "degradation"
	SuiteFingerprint = "fingerprint"

	VisibilityAllAuthenticated = "all_authenticated"
	VisibilityAllowedGroups    = "allowed_groups"
	VisibilityAdminOnly        = "admin_only"
	VisibilityDisabled         = "disabled"

	TargetModeGroup   = "group"
	TargetModeChannel = "channel"

	DegradationEnabledOptionKey    = ConfigName + ".degradation_enabled"
	FingerprintEnabledOptionKey    = ConfigName + ".fingerprint_enabled"
	BoardVisibilityOptionKey       = ConfigName + ".board_visibility"
	BoardAllowedGroupsOptionKey    = ConfigName + ".board_allowed_groups"
	SelfTestVisibilityOptionKey    = ConfigName + ".self_test_visibility"
	SelfTestAllowedGroupsOptionKey = ConfigName + ".self_test_allowed_groups"
	SelfTestCooldownOptionKey      = ConfigName + ".self_test_cooldown_seconds"
	SelfTestMaxConcurrentOptionKey = ConfigName + ".self_test_max_concurrent_per_user"
	SelfTestDailyLimitOptionKey    = ConfigName + ".self_test_daily_limit_per_user"
	ScheduleEnabledOptionKey       = ConfigName + ".schedule_enabled"
	ScheduleIntervalOptionKey      = ConfigName + ".schedule_interval_minutes"
	InspectionTargetsOptionKey     = ConfigName + ".inspection_targets"
	RetentionDaysOptionKey         = ConfigName + ".retention_days"
	JudgeModelOptionKey            = ConfigName + ".judge_model"
	JudgeGroupOptionKey            = ConfigName + ".judge_group"
	LmfpdSamplesOptionKey          = ConfigName + ".lmfp_samples"
	LmfpdStrictOptionKey           = ConfigName + ".lmfp_strict"
	LmfpdBankURLsOptionKey         = ConfigName + ".lmfp_bank_urls"
	TokenizerProbeEnabledOptionKey = ConfigName + ".tokenizer_probe_enabled"
)

// InspectionTarget describes one model/group/channel entry monitored by site inspection runs.
type InspectionTarget struct {
	PublicID        string   `json:"public_id"`
	DisplayName     string   `json:"display_name"`
	Model           string   `json:"model"`
	ReasoningEffort string   `json:"reasoning_effort"`
	EndpointType    string   `json:"endpoint_type"`
	Mode            string   `json:"mode"` // "group" | "channel"
	Group           string   `json:"group"`
	ChannelID       int      `json:"channel_id"` // admin-only; never exposed on user board
	Suites          []string `json:"suites"`     // ["degradation", "fingerprint"]
	VisibleGroups   []string `json:"visible_groups"`
	Enabled         bool     `json:"enabled"`
}

// Setting holds runtime configuration for both Degradation Test and Fingerprint Detection.
type Setting struct {
	DegradationEnabled          bool               `json:"degradation_enabled"`
	FingerprintEnabled          bool               `json:"fingerprint_enabled"`
	BoardVisibility             string             `json:"board_visibility"`
	BoardAllowedGroups          []string           `json:"board_allowed_groups"`
	SelfTestVisibility          string             `json:"self_test_visibility"`
	SelfTestAllowedGroups       []string           `json:"self_test_allowed_groups"`
	SelfTestCooldownSeconds     int                `json:"self_test_cooldown_seconds"`
	SelfTestMaxConcurrentPerUsr int                `json:"self_test_max_concurrent_per_user"`
	SelfTestDailyLimitPerUser   int                `json:"self_test_daily_limit_per_user"`
	ScheduleEnabled             bool               `json:"schedule_enabled"`
	ScheduleIntervalMinutes     int                `json:"schedule_interval_minutes"`
	InspectionTargets           []InspectionTarget `json:"inspection_targets"`
	RetentionDays               int                `json:"retention_days"`
	JudgeModel                  string             `json:"judge_model"`
	JudgeGroup                  string             `json:"judge_group"`
	LmfpdSamples                int                `json:"lmfp_samples"`
	LmfpdStrict                 bool               `json:"lmfp_strict"`
	LmfpdBankURLs               []string           `json:"lmfp_bank_urls"`
	TokenizerProbeEnabled       bool               `json:"tokenizer_probe_enabled"`
}

var modelLabSetting = Setting{
	DegradationEnabled:          true,
	FingerprintEnabled:          true,
	BoardVisibility:             VisibilityAllAuthenticated,
	BoardAllowedGroups:          []string{},
	SelfTestVisibility:          VisibilityAdminOnly,
	SelfTestAllowedGroups:       []string{},
	SelfTestCooldownSeconds:     15,
	SelfTestMaxConcurrentPerUsr: 1,
	SelfTestDailyLimitPerUser:   30,
	ScheduleEnabled:             false,
	ScheduleIntervalMinutes:     30,
	InspectionTargets:           []InspectionTarget{},
	RetentionDays:               30,
	JudgeModel:                  "",
	JudgeGroup:                  "",
	LmfpdSamples:                3,
	LmfpdStrict:                 false,
	LmfpdBankURLs:               []string{},
	TokenizerProbeEnabled:       false,
}

var modelLabSnapshot atomic.Pointer[Setting]

func init() {
	config.GlobalConfig.Register(ConfigName, &modelLabSetting)
	modelLabSetting.PublishConfig()

	resource_modules.Register(resource_modules.ModuleSpec{
		Key:        ModuleDegradationKey,
		SidebarKey: "degradationTest",
		Order:      20,
		Evaluate: func(role int, userGroups []string) resource_modules.AccessSnapshot {
			return evaluateModuleAccess(SuiteDegradation, role, userGroups)
		},
	})
	resource_modules.Register(resource_modules.ModuleSpec{
		Key:        ModuleFingerprintKey,
		SidebarKey: "fingerprintTest",
		Order:      30,
		Evaluate: func(role int, userGroups []string) resource_modules.AccessSnapshot {
			return evaluateModuleAccess(SuiteFingerprint, role, userGroups)
		},
	})
}

func evaluateModuleAccess(suite string, role int, userGroups []string) resource_modules.AccessSnapshot {
	snap := GetSettingSnapshot()
	if snap == nil {
		return resource_modules.AccessSnapshot{}
	}
	suiteEnabled := (suite == SuiteDegradation && snap.DegradationEnabled) ||
		(suite == SuiteFingerprint && snap.FingerprintEnabled)
	if !suiteEnabled {
		return resource_modules.AccessSnapshot{}
	}
	canBoard := snap.CanViewBoard(role, userGroups)
	canSelfTest := snap.CanSelfTest(role, userGroups)
	canManage := role >= common.RoleRootUser
	enabled := canBoard || canSelfTest || canManage
	return resource_modules.AccessSnapshot{
		Enabled: enabled,
		Capabilities: map[string]bool{
			"board":     canBoard,
			"self_test": canSelfTest,
			"manage":    canManage,
		},
	}
}

func GetSettingSnapshot() *Setting {
	snap := modelLabSnapshot.Load()
	if snap == nil {
		return copySetting(normalizeSetting(modelLabSetting))
	}
	return copySetting(*snap)
}

func PrepareSetting(s Setting) (Setting, error) {
	normalized := normalizeSetting(s)
	if err := normalized.ValidateConfig(); err != nil {
		return Setting{}, err
	}
	return normalized, nil
}

func (s *Setting) ValidateConfig() error {
	if !isValidBoardVisibility(s.BoardVisibility) {
		return fmt.Errorf("board_visibility must be one of all_authenticated, allowed_groups, admin_only, disabled")
	}
	if !isValidBoardVisibility(s.SelfTestVisibility) {
		return fmt.Errorf("self_test_visibility must be one of all_authenticated, allowed_groups, admin_only, disabled")
	}
	if s.SelfTestCooldownSeconds < 0 || s.SelfTestCooldownSeconds > 600 {
		return fmt.Errorf("self_test_cooldown_seconds must be between 0 and 600")
	}
	if s.SelfTestMaxConcurrentPerUsr < 1 || s.SelfTestMaxConcurrentPerUsr > 5 {
		return fmt.Errorf("self_test_max_concurrent_per_user must be between 1 and 5")
	}
	if s.SelfTestDailyLimitPerUser < 0 || s.SelfTestDailyLimitPerUser > 1000 {
		return fmt.Errorf("self_test_daily_limit_per_user must be between 0 and 1000")
	}
	if s.ScheduleIntervalMinutes < 30 || s.ScheduleIntervalMinutes > 10080 {
		return fmt.Errorf("schedule_interval_minutes must be between 30 and 10080")
	}
	if s.RetentionDays < 1 || s.RetentionDays > 365 {
		return fmt.Errorf("retention_days must be between 1 and 365")
	}
	if s.LmfpdSamples < 1 || s.LmfpdSamples > 3 {
		return fmt.Errorf("lmfp_samples must be between 1 and 3")
	}
	if s.LmfpdStrict && s.LmfpdSamples < 3 {
		return fmt.Errorf("lmfp_strict requires lmfp_samples to be 3")
	}
	for _, rawURL := range s.LmfpdBankURLs {
		parsed, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return fmt.Errorf("lmfp_bank_urls contains an invalid URL %q", rawURL)
		}
	}
	seenIDs := make(map[string]struct{}, len(s.InspectionTargets))
	for i, target := range s.InspectionTargets {
		if strings.TrimSpace(target.PublicID) == "" {
			return fmt.Errorf("inspection_targets[%d].public_id is required", i)
		}
		if len(target.PublicID) > 64 {
			return fmt.Errorf("inspection_targets[%d].public_id is too long", i)
		}
		if _, dup := seenIDs[target.PublicID]; dup {
			return fmt.Errorf("duplicate inspection target public_id %q", target.PublicID)
		}
		seenIDs[target.PublicID] = struct{}{}
		if strings.TrimSpace(target.Model) == "" {
			return fmt.Errorf("inspection_targets[%d].model is required", i)
		}
		mode := target.Mode
		if mode != TargetModeGroup && mode != TargetModeChannel {
			return fmt.Errorf("inspection_targets[%d].mode must be group or channel", i)
		}
		if mode == TargetModeChannel && target.ChannelID <= 0 {
			return fmt.Errorf("inspection_targets[%d].channel_id must be positive in channel mode", i)
		}
		if mode == TargetModeGroup && strings.TrimSpace(target.Group) == "" {
			return fmt.Errorf("inspection_targets[%d].group is required in group mode", i)
		}
		for _, suite := range target.Suites {
			if suite != SuiteDegradation && suite != SuiteFingerprint {
				return fmt.Errorf("inspection_targets[%d] contains unknown suite %q", i, suite)
			}
		}
	}
	return nil
}

func (s *Setting) PublishConfig() {
	prepared := normalizeSetting(*s)
	*s = prepared
	modelLabSnapshot.Store(copySetting(prepared))
}

func (s *Setting) CanAccessSuite(suite string, role int, userGroups []string) bool {
	if s == nil {
		return false
	}
	switch suite {
	case SuiteDegradation:
		if !s.DegradationEnabled {
			return false
		}
	case SuiteFingerprint:
		if !s.FingerprintEnabled {
			return false
		}
	default:
		return false
	}
	return role >= common.RoleRootUser || s.CanViewBoard(role, userGroups) || s.CanSelfTest(role, userGroups)
}

func (s *Setting) CanViewBoard(role int, userGroups []string) bool {
	if s == nil {
		return false
	}
	return matchesVisibility(s.BoardVisibility, s.BoardAllowedGroups, role, userGroups)
}

func (s *Setting) CanSelfTest(role int, userGroups []string) bool {
	if s == nil {
		return false
	}
	return matchesVisibility(s.SelfTestVisibility, s.SelfTestAllowedGroups, role, userGroups)
}

func (s *Setting) HasScheduledInspectionTarget() bool {
	if s == nil || !s.DegradationEnabled && !s.FingerprintEnabled {
		return false
	}
	for _, target := range s.InspectionTargets {
		if !target.Enabled {
			continue
		}
		if s.DegradationEnabled && slices.Contains(target.Suites, SuiteDegradation) {
			return true
		}
		if s.FingerprintEnabled && slices.Contains(target.Suites, SuiteFingerprint) {
			return true
		}
	}
	return false
}

func matchesVisibility(visibility string, allowedGroups []string, role int, userGroups []string) bool {
	if role >= common.RoleRootUser {
		return visibility != VisibilityDisabled
	}
	switch visibility {
	case VisibilityDisabled:
		return false
	case VisibilityAdminOnly:
		return role >= common.RoleAdminUser
	case VisibilityAllAuthenticated:
		return role >= common.RoleCommonUser
	case VisibilityAllowedGroups:
		if role >= common.RoleAdminUser {
			return true
		}
		for _, ug := range userGroups {
			if slices.Contains(allowedGroups, strings.TrimSpace(ug)) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func isValidBoardVisibility(v string) bool {
	switch v {
	case VisibilityAllAuthenticated, VisibilityAllowedGroups, VisibilityAdminOnly, VisibilityDisabled:
		return true
	default:
		return false
	}
}

func normalizeSetting(s Setting) Setting {
	if s.BoardVisibility == "" {
		s.BoardVisibility = VisibilityAllAuthenticated
	}
	if s.SelfTestVisibility == "" {
		s.SelfTestVisibility = VisibilityAdminOnly
	}
	if s.SelfTestMaxConcurrentPerUsr <= 0 {
		s.SelfTestMaxConcurrentPerUsr = 1
	}
	if s.ScheduleIntervalMinutes <= 0 {
		s.ScheduleIntervalMinutes = 30
	}
	if s.RetentionDays <= 0 {
		s.RetentionDays = 30
	}
	if s.LmfpdSamples <= 0 {
		s.LmfpdSamples = 3
	}
	s.BoardAllowedGroups = normalizeStringSlice(s.BoardAllowedGroups)
	s.SelfTestAllowedGroups = normalizeStringSlice(s.SelfTestAllowedGroups)
	s.JudgeModel = strings.TrimSpace(s.JudgeModel)
	s.JudgeGroup = strings.TrimSpace(s.JudgeGroup)

	bankURLs := make([]string, 0, len(s.LmfpdBankURLs))
	for _, raw := range s.LmfpdBankURLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !strings.HasSuffix(trimmed, "/") {
			trimmed += "/"
		}
		if !slices.Contains(bankURLs, trimmed) {
			bankURLs = append(bankURLs, trimmed)
		}
	}
	s.LmfpdBankURLs = bankURLs

	targets := make([]InspectionTarget, 0, len(s.InspectionTargets))
	for _, target := range s.InspectionTargets {
		t := target
		t.PublicID = strings.TrimSpace(t.PublicID)
		t.DisplayName = strings.TrimSpace(t.DisplayName)
		t.Model = strings.TrimSpace(t.Model)
		t.ReasoningEffort = strings.TrimSpace(t.ReasoningEffort)
		t.EndpointType = strings.TrimSpace(t.EndpointType)
		t.Mode = strings.TrimSpace(t.Mode)
		if t.Mode == "" {
			if t.ChannelID > 0 {
				t.Mode = TargetModeChannel
			} else {
				t.Mode = TargetModeGroup
			}
		}
		t.Group = strings.TrimSpace(t.Group)
		t.VisibleGroups = normalizeStringSlice(t.VisibleGroups)
		t.Suites = normalizeSuites(t.Suites)
		if t.DisplayName == "" {
			t.DisplayName = t.Model
		}
		targets = append(targets, t)
	}
	s.InspectionTargets = targets
	return s
}

func normalizeSuites(suites []string) []string {
	out := make([]string, 0, 2)
	for _, raw := range suites {
		s := strings.TrimSpace(raw)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return []string{SuiteDegradation}
	}
	return out
}

func normalizeStringSlice(items []string) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || slices.Contains(out, trimmed) {
			continue
		}
		out = append(out, trimmed)
	}
	slices.Sort(out)
	return out
}

func copySetting(s Setting) *Setting {
	cp := s
	cp.BoardAllowedGroups = append([]string{}, s.BoardAllowedGroups...)
	cp.SelfTestAllowedGroups = append([]string{}, s.SelfTestAllowedGroups...)
	cp.LmfpdBankURLs = append([]string{}, s.LmfpdBankURLs...)
	cp.InspectionTargets = make([]InspectionTarget, len(s.InspectionTargets))
	for i, target := range s.InspectionTargets {
		t := target
		t.Suites = append([]string{}, target.Suites...)
		t.VisibleGroups = append([]string{}, target.VisibleGroups...)
		cp.InspectionTargets[i] = t
	}
	return &cp
}
