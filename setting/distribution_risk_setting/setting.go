package distribution_risk_setting

import (
	"fmt"
	"github.com/QuantumNous/new-api/setting/config"
	"sync/atomic"
)

const (
	ModeDisabled = "disabled"
	ModeShadow   = "shadow"
	ModeEnforce  = "enforce"
)

type DistributionRiskSetting struct {
	Enabled                     bool   `json:"enabled"`
	Mode                        string `json:"mode"`
	Preset                      string `json:"preset"`
	ShortWindowMinutes          int    `json:"short_window_minutes"`
	IPPrefixThreshold           int    `json:"ip_prefix_threshold"`
	ConcurrentIPPrefixThreshold int    `json:"concurrent_ip_prefix_threshold"`
	ClientFamilyThreshold       int    `json:"client_family_threshold"`
	ModelDiversityThreshold     int    `json:"model_diversity_threshold"`
	RPMThreshold                int    `json:"rpm_threshold"`
	ConcurrencyThreshold        int    `json:"concurrency_threshold"`
	ActiveHoursThreshold        int    `json:"active_hours_threshold"`
	BaselineMinDays             int    `json:"baseline_min_days"`
	BaselineMinRequests         int    `json:"baseline_min_requests"`
	BaselineMultiplier          int    `json:"baseline_multiplier"`
	AlertScore                  int    `json:"alert_score"`
	RateLimitScore              int    `json:"rate_limit_score"`
	HoldScore                   int    `json:"hold_score"`
	RateLimitRPM                int    `json:"rate_limit_rpm"`
	RateLimitConcurrency        int    `json:"rate_limit_concurrency"`
	RateLimitTTLMinutes         int    `json:"rate_limit_ttl_minutes"`
	CascadeUserTokens           bool   `json:"cascade_user_tokens"`
	// Legacy option names remain readable. StartedAt never changes the mode.
	StartedAt         int64 `json:"started_at"`
	IPFloor           int   `json:"ip_floor"`
	UserAgentFloor    int   `json:"user_agent_floor"`
	SessionFloor      int   `json:"session_floor"`
	RequestsPerMinute int   `json:"requests_per_minute_floor"`
	ConcurrencyFloor  int   `json:"concurrency_floor"`
	MinRequests       int   `json:"min_requests"`
	MinActiveDays     int   `json:"min_active_days"`
}

func Defaults() DistributionRiskSetting {
	s := DistributionRiskSetting{
		Mode: ModeDisabled, Preset: "standard", ShortWindowMinutes: 5,
		IPPrefixThreshold: 4, ConcurrentIPPrefixThreshold: 3, ClientFamilyThreshold: 3,
		ModelDiversityThreshold: 4, RPMThreshold: 60, ConcurrencyThreshold: 15,
		ActiveHoursThreshold: 20, BaselineMinDays: 3, BaselineMinRequests: 100, BaselineMultiplier: 3,
		AlertScore: 60, RateLimitScore: 75, HoldScore: 90,
		RateLimitRPM: 10, RateLimitConcurrency: 2, RateLimitTTLMinutes: 15, SessionFloor: 5,
	}
	s.syncAliases()
	return s
}

// ApplyPreset supplies recommended thresholds before explicit request overrides.
func (s *DistributionRiskSetting) ApplyPreset(preset string) {
	d := Defaults()
	s.Preset = preset
	s.IPPrefixThreshold, s.ConcurrentIPPrefixThreshold = d.IPPrefixThreshold, d.ConcurrentIPPrefixThreshold
	s.ClientFamilyThreshold, s.ModelDiversityThreshold = d.ClientFamilyThreshold, d.ModelDiversityThreshold
	s.RPMThreshold, s.ConcurrencyThreshold = d.RPMThreshold, d.ConcurrencyThreshold
	s.ActiveHoursThreshold, s.BaselineMultiplier = d.ActiveHoursThreshold, d.BaselineMultiplier
	s.AlertScore, s.RateLimitScore, s.HoldScore = d.AlertScore, d.RateLimitScore, d.HoldScore
	s.ShortWindowMinutes, s.BaselineMinDays, s.BaselineMinRequests = d.ShortWindowMinutes, d.BaselineMinDays, d.BaselineMinRequests
	s.RateLimitRPM, s.RateLimitConcurrency, s.RateLimitTTLMinutes = d.RateLimitRPM, d.RateLimitConcurrency, d.RateLimitTTLMinutes
	if preset == "relaxed" {
		s.IPPrefixThreshold, s.ConcurrentIPPrefixThreshold = 8, 5
		s.ClientFamilyThreshold, s.ModelDiversityThreshold = 5, 6
		s.RPMThreshold, s.ConcurrencyThreshold = 120, 30
		s.ActiveHoursThreshold, s.BaselineMultiplier = 22, 4
	} else if preset == "strict" {
		s.IPPrefixThreshold, s.ConcurrentIPPrefixThreshold = 3, 2
		s.ClientFamilyThreshold, s.ModelDiversityThreshold = 2, 3
		s.RPMThreshold, s.ConcurrencyThreshold = 30, 8
		s.ActiveHoursThreshold, s.BaselineMultiplier = 18, 2
	}
	s.syncAliases()
}

var setting = Defaults()
var snapshot atomic.Pointer[DistributionRiskSetting]

func init() {
	config.GlobalConfig.Register("distribution_risk_setting", &setting)
	setting.PublishConfig()
}

func GetSnapshot() DistributionRiskSetting { return *snapshot.Load() }
func CurrentMode() string                  { return GetSnapshot().Mode }

func (s *DistributionRiskSetting) syncAliases() {
	s.IPFloor, s.UserAgentFloor = s.IPPrefixThreshold, s.ClientFamilyThreshold
	s.RequestsPerMinute, s.ConcurrencyFloor = s.RPMThreshold, s.ConcurrencyThreshold
	s.MinRequests, s.MinActiveDays = s.BaselineMinRequests, s.BaselineMinDays
}

func (s *DistributionRiskSetting) ValidateConfig() error {
	old := GetSnapshot()
	// Old writers only know enabled and the v1 threshold names.
	if s.Mode == old.Mode && s.Enabled != old.Enabled {
		s.Mode = ModeDisabled
		if s.Enabled {
			s.Mode = ModeShadow
		}
	}
	for _, pair := range []struct {
		legacy                *int
		current               *int
		oldLegacy, oldCurrent int
	}{
		{&s.IPFloor, &s.IPPrefixThreshold, old.IPFloor, old.IPPrefixThreshold},
		{&s.UserAgentFloor, &s.ClientFamilyThreshold, old.UserAgentFloor, old.ClientFamilyThreshold},
		{&s.RequestsPerMinute, &s.RPMThreshold, old.RequestsPerMinute, old.RPMThreshold},
		{&s.ConcurrencyFloor, &s.ConcurrencyThreshold, old.ConcurrencyFloor, old.ConcurrencyThreshold},
		{&s.MinRequests, &s.BaselineMinRequests, old.MinRequests, old.BaselineMinRequests},
		{&s.MinActiveDays, &s.BaselineMinDays, old.MinActiveDays, old.BaselineMinDays},
	} {
		if *pair.legacy != pair.oldLegacy && *pair.current == pair.oldCurrent {
			*pair.current = *pair.legacy
		}
	}
	if s.Mode != ModeDisabled && s.Mode != ModeShadow && s.Mode != ModeEnforce {
		return fmt.Errorf("invalid distribution risk mode")
	}
	if s.Preset != "relaxed" && s.Preset != "standard" && s.Preset != "strict" && s.Preset != "custom" {
		return fmt.Errorf("invalid distribution risk preset")
	}
	for _, limit := range []struct {
		name            string
		value, min, max int
	}{
		{"short_window_minutes", s.ShortWindowMinutes, 1, 60},
		{"ip_prefix_threshold", s.IPPrefixThreshold, 2, 1000},
		{"concurrent_ip_prefix_threshold", s.ConcurrentIPPrefixThreshold, 2, 1000},
		{"client_family_threshold", s.ClientFamilyThreshold, 2, 100},
		{"model_diversity_threshold", s.ModelDiversityThreshold, 2, 100},
		{"rpm_threshold", s.RPMThreshold, 10, 100000},
		{"concurrency_threshold", s.ConcurrencyThreshold, 2, 10000},
		{"active_hours_threshold", s.ActiveHoursThreshold, 8, 24},
		{"baseline_min_days", s.BaselineMinDays, 1, 30},
		{"baseline_min_requests", s.BaselineMinRequests, 20, 1000000},
		{"baseline_multiplier", s.BaselineMultiplier, 2, 20},
		{"rate_limit_rpm", s.RateLimitRPM, 1, 1000},
		{"rate_limit_concurrency", s.RateLimitConcurrency, 1, 100},
		{"rate_limit_ttl_minutes", s.RateLimitTTLMinutes, 1, 1440},
	} {
		if limit.value < limit.min || limit.value > limit.max {
			return fmt.Errorf("%s must be between %d and %d", limit.name, limit.min, limit.max)
		}
	}
	if s.AlertScore < 1 || s.AlertScore >= s.RateLimitScore || s.RateLimitScore >= s.HoldScore || s.HoldScore > 100 {
		return fmt.Errorf("scores must satisfy 1 <= alert < rate_limit < hold <= 100")
	}
	if s.StartedAt < 0 {
		return fmt.Errorf("start time cannot be negative")
	}
	s.Enabled = s.Mode != ModeDisabled
	s.syncAliases()
	return nil
}

func (s *DistributionRiskSetting) PublishConfig() { copy := *s; snapshot.Store(&copy) }
