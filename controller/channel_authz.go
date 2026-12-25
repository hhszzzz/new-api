package controller

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
)

func redactChannelSensitivePromptReplacements(channel *model.Channel) {
	if channel == nil || channel.OtherSettings == "" {
		return
	}
	var settings map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
		channel.OtherSettings = "{}"
		return
	}
	delete(settings, "sensitive_words_replace")
	delete(settings, "sensitive_patterns_replace")
	if len(settings) == 0 {
		channel.OtherSettings = ""
		return
	}
	encoded, err := common.Marshal(settings)
	if err != nil {
		channel.OtherSettings = "{}"
		return
	}
	channel.OtherSettings = string(encoded)
}

func redactChannelReadSettings(callerID, callerRole int, channels []*model.Channel) {
	if authz.Can(callerID, callerRole, authz.ChannelSensitiveWrite) {
		return
	}
	for _, channel := range channels {
		redactChannelSensitivePromptReplacements(channel)
	}
}

func equalChannelOtherSettingsJSON(left, right string) bool {
	if left == right {
		return true
	}
	var leftSettings, rightSettings map[string]any
	if common.UnmarshalJsonStr(left, &leftSettings) != nil || common.UnmarshalJsonStr(right, &rightSettings) != nil {
		return false
	}
	return reflect.DeepEqual(leftSettings, rightSettings)
}

// preserveUnspecifiedSensitivePromptReplacements keeps redacted rules from
// disappearing when a ChannelWrite-only caller saves an unrelated channel
// field. Explicitly submitted values remain visible to the existing sensitive
// change check and are rejected without ChannelSensitiveWrite.
func preserveUnspecifiedSensitivePromptReplacements(channel *PatchChannel, origin *model.Channel, requestData map[string]any) error {
	if channel == nil || origin == nil {
		return nil
	}
	settingsValue, provided := requestData["settings"]
	if !provided || settingsValue == nil {
		return nil
	}
	var submitted map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &submitted); err != nil {
		return fmt.Errorf("decode channel settings before preserving sensitive prompt replacements: %w", err)
	}
	var current hostdto.ChannelOtherSettings
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &current); err != nil {
		return fmt.Errorf("decode channel settings before preserving sensitive prompt replacements: %w", err)
	}
	original := origin.GetOtherSettings()
	if _, explicitlySubmitted := submitted["sensitive_words_replace"]; !explicitlySubmitted {
		current.SensitiveWordsReplace = original.SensitiveWordsReplace
	}
	if _, explicitlySubmitted := submitted["sensitive_patterns_replace"]; !explicitlySubmitted {
		current.SensitivePatternsReplace = original.SensitivePatternsReplace
	}
	channel.SetOtherSettings(current)
	return nil
}

func channelHasSensitiveChanges(channel *PatchChannel, origin *model.Channel, requestData map[string]any) bool {
	if _, ok := requestData["type"]; ok && channel.Type != origin.Type {
		return true
	}
	if _, ok := requestData["key"]; ok && channel.Key != "" && channel.Key != origin.Key {
		return true
	}
	if _, ok := requestData["base_url"]; ok && !equalStringPtr(channel.BaseURL, origin.BaseURL) {
		return true
	}
	if _, ok := requestData["aggregate_id"]; ok && !equalIntPtr(channel.AggregateId, origin.AggregateId) {
		return true
	}
	if _, ok := requestData["inherit_aggregate_base_url"]; ok && channel.InheritAggregateBaseURL != origin.InheritAggregateBaseURL {
		return true
	}
	if _, ok := requestData["inherit_aggregate_proxy"]; ok && channel.InheritAggregateProxy != origin.InheritAggregateProxy {
		return true
	}
	if _, ok := requestData["inherit_aggregate_client_policy"]; ok && channel.InheritAggregateClientPolicy != origin.InheritAggregateClientPolicy {
		return true
	}
	if _, ok := requestData["inherit_aggregate_header_override"]; ok && channel.InheritAggregateHeaderOverride != origin.InheritAggregateHeaderOverride {
		return true
	}
	if _, ok := requestData["openai_organization"]; ok && !equalStringPtr(channel.OpenAIOrganization, origin.OpenAIOrganization) {
		return true
	}
	if _, ok := requestData["header_override"]; ok && !equalStringPtr(channel.HeaderOverride, origin.HeaderOverride) {
		return true
	}
	if _, ok := requestData["param_override"]; ok && !equalStringPtr(channel.ParamOverride, origin.ParamOverride) {
		return true
	}
	if _, ok := requestData["setting"]; ok && !equalStringPtr(channel.Setting, origin.Setting) {
		return true
	}
	if _, ok := requestData["other"]; ok && channel.Other != origin.Other {
		return true
	}
	if _, ok := requestData["settings"]; ok && !equalChannelOtherSettingsJSON(channel.OtherSettings, origin.OtherSettings) {
		return true
	}
	if _, ok := requestData["key_mode"]; ok && channel.KeyMode != nil {
		return true
	}
	// Fail closed: any field present in the request that is neither a known
	// sensitive field (gated above) nor an explicitly classified non-sensitive
	// field must be treated as sensitive. This keeps a newly added channel field
	// from silently becoming editable by ChannelWrite-only admins until it is
	// consciously classified in channelNonSensitiveFields.
	for field := range requestData {
		if _, ok := channelSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelNonSensitiveFields[field]; ok {
			continue
		}
		if _, ok := channelOperationalFields[field]; ok {
			continue
		}
		if _, ok := channelReadOnlyFields[field]; ok {
			continue
		}
		return true
	}
	return false
}

// channelSensitiveFields lists the channel fields whose modification requires
// ChannelSensitiveWrite. They are each checked individually in
// channelHasSensitiveChanges with a precise old-vs-new comparison; this set is
// used to exclude them from the fail-closed scan for unknown fields.
var channelSensitiveFields = map[string]struct{}{
	"type":                              {},
	"key":                               {},
	"base_url":                          {},
	"aggregate_id":                      {},
	"inherit_aggregate_base_url":        {},
	"inherit_aggregate_proxy":           {},
	"inherit_aggregate_client_policy":   {},
	"inherit_aggregate_header_override": {},
	"openai_organization":               {},
	"header_override":                   {},
	"param_override":                    {},
	"setting":                           {},
	"other":                             {},
	"settings":                          {},
	"key_mode":                          {},
}

// channelOperationalFields lists fields managed by operation endpoints instead
// of the general channel edit endpoint.
var channelOperationalFields = map[string]struct{}{
	"status": {},
}

// channelReadOnlyFields lists server-managed/accounting fields that the general
// channel edit endpoint must ignore even if a client sends them.
var channelReadOnlyFields = map[string]struct{}{
	"created_time":         {},
	"disable_reasons":      {},
	"test_time":            {},
	"response_time":        {},
	"balance":              {},
	"balance_updated_time": {},
	"used_quota":           {},
	"effective_status":     {},
	"schedule_state":       {},
	"balance_detail":       {},
}

func clearChannelReadOnlyFields(channel *PatchChannel, requestData map[string]any) {
	if _, ok := requestData["created_time"]; ok {
		channel.CreatedTime = 0
	}
	if _, ok := requestData["test_time"]; ok {
		channel.TestTime = 0
	}
	if _, ok := requestData["response_time"]; ok {
		channel.ResponseTime = 0
	}
	if _, ok := requestData["balance"]; ok {
		channel.Balance = 0
	}
	if _, ok := requestData["balance_updated_time"]; ok {
		channel.BalanceUpdatedTime = 0
	}
	if _, ok := requestData["used_quota"]; ok {
		channel.UsedQuota = 0
	}
	if _, ok := requestData["balance_detail"]; ok {
		channel.BalanceDetail = nil
	}
}

// channelNonSensitiveFields lists routing / server-managed channel
// fields a ChannelWrite admin may edit without ChannelSensitiveWrite. When a new
// field is added to model.Channel it must be added to either this set or
// channelSensitiveFields or channelOperationalFields; otherwise it falls through
// to the fail-closed branch and is treated as sensitive. The
// TestChannelFieldsAreClassified guard test enforces this.
var channelNonSensitiveFields = map[string]struct{}{
	"id":                        {},
	"test_model":                {},
	"name":                      {},
	"weight":                    {},
	"models":                    {},
	"group":                     {},
	"model_mapping":             {},
	"status_code_mapping":       {},
	"priority":                  {},
	"rpm_limit":                 {},
	"concurrency_limit":         {},
	"user_rate_limits":          {},
	"auto_ban":                  {},
	"other_info":                {},
	"tag":                       {},
	"remark":                    {},
	"schedule":                  {},
	"channel_info":              {},
	"multi_key_mode":            {},
	"aggregate_name":            {},
	"aggregate_base_url":        {},
	"aggregate_remark":          {},
	"aggregate_balance_mode":    {},
	"aggregate_proxy":           {},
	"aggregate_client_policy":   {},
	"aggregate_header_override": {},
}

func equalIntPtr(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
