package model

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
)

func UpdateModelLabSetting(s model_lab_setting.Setting) error {
	prepared, err := model_lab_setting.PrepareSetting(s)
	if err != nil {
		return err
	}
	boardGroupsJSON, err := common.Marshal(prepared.BoardAllowedGroups)
	if err != nil {
		return err
	}
	selfTestGroupsJSON, err := common.Marshal(prepared.SelfTestAllowedGroups)
	if err != nil {
		return err
	}
	targetsJSON, err := common.Marshal(prepared.InspectionTargets)
	if err != nil {
		return err
	}
	bankURLsJSON, err := common.Marshal(prepared.LmfpdBankURLs)
	if err != nil {
		return err
	}

	return UpdateOptionsBulk(map[string]string{
		model_lab_setting.DegradationEnabledOptionKey:    strconv.FormatBool(prepared.DegradationEnabled),
		model_lab_setting.FingerprintEnabledOptionKey:    strconv.FormatBool(prepared.FingerprintEnabled),
		model_lab_setting.BoardVisibilityOptionKey:       prepared.BoardVisibility,
		model_lab_setting.BoardAllowedGroupsOptionKey:    string(boardGroupsJSON),
		model_lab_setting.SelfTestVisibilityOptionKey:    prepared.SelfTestVisibility,
		model_lab_setting.SelfTestAllowedGroupsOptionKey: string(selfTestGroupsJSON),
		model_lab_setting.SelfTestCooldownOptionKey:      strconv.Itoa(prepared.SelfTestCooldownSeconds),
		model_lab_setting.SelfTestMaxConcurrentOptionKey: strconv.Itoa(prepared.SelfTestMaxConcurrentPerUsr),
		model_lab_setting.SelfTestDailyLimitOptionKey:    strconv.Itoa(prepared.SelfTestDailyLimitPerUser),
		model_lab_setting.ScheduleEnabledOptionKey:       strconv.FormatBool(prepared.ScheduleEnabled),
		model_lab_setting.ScheduleIntervalOptionKey:      strconv.Itoa(prepared.ScheduleIntervalMinutes),
		model_lab_setting.InspectionTargetsOptionKey:     string(targetsJSON),
		model_lab_setting.RetentionDaysOptionKey:         strconv.Itoa(prepared.RetentionDays),
		model_lab_setting.JudgeModelOptionKey:            prepared.JudgeModel,
		model_lab_setting.JudgeGroupOptionKey:            prepared.JudgeGroup,
		model_lab_setting.LmfpdSamplesOptionKey:          strconv.Itoa(prepared.LmfpdSamples),
		model_lab_setting.LmfpdStrictOptionKey:           strconv.FormatBool(prepared.LmfpdStrict),
		model_lab_setting.LmfpdBankURLsOptionKey:         string(bankURLsJSON),
		model_lab_setting.TokenizerProbeEnabledOptionKey: strconv.FormatBool(prepared.TokenizerProbeEnabled),
	})
}
