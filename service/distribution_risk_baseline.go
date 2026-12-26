package service

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
)

type distributionRiskSample struct {
	IPPrefixes, ConcurrentIPPrefixes, ClientFamilies, Models int
	ActiveHours, PeakRate, PeakConcurrent, Requests          int
}

type distributionRiskBaseline struct {
	Days, Requests                                                    int
	IPPrefixes, ClientFamilies, ActiveHours, PeakRate, PeakConcurrent int
}

type distributionRiskScopeResult struct {
	ScopeKey, ScopeKind             string
	ScopeID, UserID, TriggerTokenID int
	Current                         distributionRiskSample
	Score                           int
	Level, Summary                  string
	CategoryScores                  map[string]int
	RuleHits                        []model.DistributionRiskRuleHit
	TokenIDs                        []int
}

func loadDistributionRiskBaseline(kind string, id int, now time.Time) (distributionRiskBaseline, error) {
	stats, err := model.ListDistributionRiskBaselineDays(kind, id, now)
	if err != nil {
		return distributionRiskBaseline{}, err
	}
	baseline := distributionRiskBaseline{Days: len(stats)}
	values := make([][]int, 5)
	for _, stat := range stats {
		baseline.Requests += stat.Requests
		for i, value := range []int{stat.UniqueIPPrefixes, stat.UniqueClientFamilies, stat.ActiveHours, stat.PeakRPM, stat.PeakConcurrent} {
			values[i] = append(values[i], value)
		}
	}
	targets := []*int{&baseline.IPPrefixes, &baseline.ClientFamilies, &baseline.ActiveHours, &baseline.PeakRate, &baseline.PeakConcurrent}
	for i, target := range targets {
		if len(values[i]) == 0 {
			continue
		}
		slices.Sort(values[i])
		*target = values[i][max(0, int(math.Ceil(float64(len(values[i]))*.9))-1)]
	}
	return baseline, nil
}

func evaluateDistributionRisk(result *distributionRiskScopeResult, baseline distributionRiskBaseline, s distribution_risk_setting.DistributionRiskSetting) {
	current := result.Current
	result.RuleHits = make([]model.DistributionRiskRuleHit, 0)
	result.CategoryScores = map[string]int{"realtime": 0, "profile": 0}
	// Separate signals are deliberately bounded. Sessions never contribute points.
	rules := []struct {
		rule, category, label   string
		value, threshold, score int
	}{
		{"ip_prefixes", "realtime", "Distinct network prefixes", current.IPPrefixes, s.IPPrefixThreshold, 20},
		{"concurrent_ip_prefixes", "realtime", "Network prefixes active within 60 seconds", current.ConcurrentIPPrefixes, s.ConcurrentIPPrefixThreshold, 25},
		{"client_families", "realtime", "Concurrent client families", current.ClientFamilies, s.ClientFamilyThreshold, 20},
		{"model_diversity", "realtime", "Concurrent models and protocols", current.Models, s.ModelDiversityThreshold, 15},
		{"rpm", "realtime", "Peak requests per minute", current.PeakRate, s.RPMThreshold, 10},
		{"concurrency", "realtime", "Peak concurrent requests", current.PeakConcurrent, s.ConcurrencyThreshold, 10},
		{"active_hours", "profile", "Active hours in 24 hours", current.ActiveHours, s.ActiveHoursThreshold, 60},
	}
	for _, rule := range rules {
		if rule.value < rule.threshold {
			continue
		}
		result.RuleHits = append(result.RuleHits, model.DistributionRiskRuleHit{Rule: rule.rule, Category: rule.category, Label: rule.label, Value: rule.value, Threshold: rule.threshold, Score: rule.score, Detail: "Absolute threshold reached"})
		result.CategoryScores[rule.category] += rule.score
	}
	ready := baseline.Days >= s.BaselineMinDays && baseline.Requests >= s.BaselineMinRequests
	for _, rule := range []struct {
		rule, label              string
		value, floor, historical int
	}{
		{"baseline_ip_prefixes", "Network prefix baseline deviation", current.IPPrefixes, s.IPPrefixThreshold, baseline.IPPrefixes},
		{"baseline_client_families", "Client family baseline deviation", current.ClientFamilies, s.ClientFamilyThreshold, baseline.ClientFamilies},
		{"baseline_rpm", "Request rate baseline deviation", current.PeakRate, s.RPMThreshold, baseline.PeakRate},
		{"baseline_concurrency", "Concurrency baseline deviation", current.PeakConcurrent, s.ConcurrencyThreshold, baseline.PeakConcurrent},
	} {
		if !ready || rule.historical <= 0 || rule.value < rule.floor || int64(rule.value) < int64(rule.historical)*int64(s.BaselineMultiplier) {
			continue
		}
		result.RuleHits = append(result.RuleHits, model.DistributionRiskRuleHit{Rule: rule.rule, Category: "profile", Label: rule.label, Value: rule.value, Threshold: rule.historical * s.BaselineMultiplier, Score: 10, Detail: fmt.Sprintf("At least %d and %dx clean-day P90", rule.floor, s.BaselineMultiplier)})
		result.CategoryScores["profile"] += 10
	}
	result.Score = min(100, result.CategoryScores["realtime"]+result.CategoryScores["profile"])
	result.Level = "low"
	if result.Score >= s.HoldScore {
		result.Level = "high"
	} else if result.Score >= s.AlertScore {
		result.Level = "medium"
	}
	labels := make([]string, 0, len(result.RuleHits))
	for _, hit := range result.RuleHits {
		labels = append(labels, hit.Label)
	}
	result.Summary = trimDistributionRiskValue(strings.Join(labels, ", "), 512)
}

func distributionRiskAction(mode string, score int, s distribution_risk_setting.DistributionRiskSetting) string {
	if mode != distribution_risk_setting.ModeEnforce {
		return "observe"
	}
	if score >= s.HoldScore {
		return "hold"
	}
	if score >= s.RateLimitScore {
		return "rate_limit"
	}
	if score >= s.AlertScore {
		return "alert"
	}
	return "observe"
}
