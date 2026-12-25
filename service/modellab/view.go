package modellab

import (
	"context"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

type RunDTO struct {
	RunID            string      `json:"run_id"`
	Mode             string      `json:"mode"`
	Suite            string      `json:"suite"`
	TriggerType      string      `json:"trigger_type"`
	Status           string      `json:"status"`
	BankBuiltAt      string      `json:"bank_built_at,omitempty"`
	TotalTargets     int         `json:"total_targets"`
	CompletedTargets int         `json:"completed_targets"`
	Summary          *RunSummary `json:"summary,omitempty"`
	ErrorMessage     string      `json:"error_message,omitempty"`
	StartedAt        int64       `json:"started_at"`
	FinishedAt       int64       `json:"finished_at"`
}

func ToRunDTO(run model.ModelLabRun, includeAdminFields bool) RunDTO {
	var summary *RunSummary
	if run.SummaryJSON != "" {
		var decoded RunSummary
		if err := common.Unmarshal([]byte(run.SummaryJSON), &decoded); err == nil {
			summary = &decoded
		}
	}
	dto := RunDTO{
		RunID: run.RunID, Mode: run.Mode, Suite: run.Suite, TriggerType: run.TriggerType,
		Status: run.Status, BankBuiltAt: run.BankBuiltAt, TotalTargets: run.TotalTargets,
		CompletedTargets: run.CompletedTargets, Summary: summary, StartedAt: run.StartedAt,
		FinishedAt: run.FinishedAt,
	}
	if includeAdminFields || run.Mode == model.ModelLabModeSelfTest {
		dto.ErrorMessage = run.ErrorMessage
	}
	if !includeAdminFields && run.Mode == model.ModelLabModeBoard {
		dto.TotalTargets = 0
		dto.CompletedTargets = 0
		dto.Summary = nil
	}
	return dto
}

type TimelineRunDTO struct {
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
}

type TimelinePointDTO struct {
	RunID          string   `json:"run_id"`
	TargetPublicID string   `json:"target_public_id"`
	DisplayName    string   `json:"display_name"`
	ModelName      string   `json:"model_name"`
	GroupName      string   `json:"group_name,omitempty"`
	ProbeKey       string   `json:"probe_key"`
	Status         string   `json:"status"`
	Score          *float64 `json:"score,omitempty"`
	Verdict        string   `json:"verdict,omitempty"`
	DetectedModel  string   `json:"detected_model,omitempty"`
	Confidence     *float64 `json:"confidence,omitempty"`
	LatencyMs      int64    `json:"latency_ms"`
	CreatedAt      int64    `json:"created_at"`
}

type SelfTestCaseDTO struct {
	CaseKey        string  `json:"case_key"`
	Category       string  `json:"category"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	Prompt         string  `json:"prompt,omitempty"`
	Renderer       string  `json:"renderer,omitempty"`
	ExpectedAnswer string  `json:"expected_answer,omitempty"`
	Weight         float64 `json:"weight"`
	Enabled        bool    `json:"enabled"`
	IncludeInBoard bool    `json:"include_in_board"`
	AllowSelfTest  bool    `json:"allow_self_test"`
	SortOrder      int     `json:"sort_order"`
}

func ToSelfTestCaseDTO(item model.ModelLabCase) SelfTestCaseDTO {
	weight := item.Weight
	if weight <= 0 {
		weight = 1
	}
	return SelfTestCaseDTO{
		CaseKey: item.CaseKey, Category: item.Category, Title: item.Title,
		Description: item.Description, Prompt: string(item.Prompt), Renderer: item.Renderer,
		ExpectedAnswer: ExtractCaseExpectedAnswer(item), Weight: weight, Enabled: item.Enabled,
		IncludeInBoard: item.IncludeInBoard, AllowSelfTest: item.AllowSelfTest, SortOrder: item.SortOrder,
	}
}

func FilterBoardResultsForUser(results []model.ModelLabResult, cfg *model_lab_setting.Setting, role int, userGroups []string) []BoardResultDTO {
	includeAdmin := role >= common.RoleRootUser
	targetVisibility := make(map[string][]string, len(cfg.InspectionTargets))
	for _, target := range cfg.InspectionTargets {
		targetVisibility[target.PublicID] = target.VisibleGroups
	}
	var authorizedGroups []string
	if !includeAdmin {
		authorized := service.GetAuthorizedUserGroups(userGroups)
		authorizedGroups = make([]string, 0, len(authorized))
		for group := range authorized {
			authorizedGroups = append(authorizedGroups, group)
		}
	}
	out := make([]BoardResultDTO, 0, len(results))
	for _, result := range results {
		if !includeAdmin {
			visible, configured := targetVisibility[result.TargetPublicID]
			if !configured || len(visible) > 0 && !hasGroupIntersection(authorizedGroups, visible) {
				continue
			}
		}
		out = append(out, ToBoardResultDTO(result, includeAdmin))
	}
	return out
}

func hasGroupIntersection(a, b []string) bool {
	for _, item := range a {
		if slices.Contains(b, item) {
			return true
		}
	}
	return false
}

func ScheduleEnabled(cfg *model_lab_setting.Setting) bool {
	return cfg != nil && cfg.ScheduleEnabled && cfg.HasScheduledInspectionTarget()
}

func NextScheduledRunAt(cfg *model_lab_setting.Setting, latestTask *model.SystemTask, now int64) int64 {
	if !ScheduleEnabled(cfg) {
		return 0
	}
	if latestTask == nil {
		return now
	}
	if latestTask.Status == model.SystemTaskStatusPending || latestTask.Status == model.SystemTaskStatusRunning {
		return 0
	}
	intervalMinutes := max(cfg.ScheduleIntervalMinutes, 30)
	base := latestTask.UpdatedAt
	if base <= 0 {
		base = latestTask.CreatedAt
	}
	if base <= 0 {
		return now
	}
	nextRunAt := base + int64(intervalMinutes)*60
	if nextRunAt <= now {
		return now
	}
	return nextRunAt
}

func AttachProbeLabels(ctx context.Context, dtos []BoardResultDTO) {
	if len(dtos) == 0 {
		return
	}
	needsLabels := false
	for i := range dtos {
		if dtos[i].ProbeLabel == "" && dtos[i].Suite == model_lab_setting.SuiteDegradation {
			needsLabels = true
			break
		}
	}
	if !needsLabels {
		return
	}
	cases, err := model.ListModelLabCases(ctx, false)
	if err != nil || len(cases) == 0 {
		return
	}
	labels := make(map[string]string, len(cases))
	for _, item := range cases {
		labels[item.CaseKey] = item.Title
	}
	for i := range dtos {
		if dtos[i].ProbeLabel == "" {
			dtos[i].ProbeLabel = labels[dtos[i].ProbeKey]
		}
	}
}
