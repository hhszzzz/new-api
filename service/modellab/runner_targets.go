package modellab

import (
	"context"
	"strings"

	"github.com/QuantumNous/new-api/model"
)

// ValidateDegradationSelfTestSelection rejects stale, disabled, or over-limit
// case selections before the controller reserves a user's self-test allowance.
func ValidateDegradationSelfTestSelection(ctx context.Context, caseKeys []string) error {
	if len(caseKeys) == 0 || len(caseKeys) > MaxSelfTestCasesPerRun {
		return ErrInvalidSelfTestCaseSelection
	}
	if err := EnsureBuiltinCases(ctx); err != nil {
		return err
	}
	cases, err := model.ListModelLabCases(ctx, true)
	if err != nil {
		return err
	}
	if len(selectSelfTestCases(cases, caseKeys)) == 0 {
		return ErrInvalidSelfTestCaseSelection
	}
	return nil
}

func selectSelfTestCases(all []model.ModelLabCase, requestedKeys []string) []model.ModelLabCase {
	allowed := make([]model.ModelLabCase, 0, len(all))
	for _, c := range all {
		if c.Enabled && c.AllowSelfTest {
			allowed = append(allowed, c)
		}
	}
	if len(requestedKeys) == 0 {
		return allowed
	}
	wanted := make(map[string]struct{}, len(requestedKeys))
	for _, k := range requestedKeys {
		trimmed := strings.TrimSpace(k)
		if trimmed != "" {
			wanted[trimmed] = struct{}{}
		}
	}
	out := make([]model.ModelLabCase, 0, len(wanted))
	for _, c := range allowed {
		if _, ok := wanted[c.CaseKey]; ok {
			out = append(out, c)
		}
	}
	return out
}

func buildCaseWeightMap(cases []model.ModelLabCase) map[string]float64 {
	if len(cases) == 0 {
		return nil
	}
	weights := make(map[string]float64, len(cases))
	for _, c := range cases {
		if c.CaseKey == "" {
			continue
		}
		w := c.Weight
		if w <= 0 {
			w = 1.0
		}
		weights[c.CaseKey] = w
	}
	return weights
}
