package model

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"gorm.io/gorm"
)

type contentModerationPluginConfig struct {
	URL        string   `json:"url"`
	APIKey     string   `json:"apiKey"`
	Model      string   `json:"model"`
	Scope      string   `json:"scope"`
	Images     *bool    `json:"images"`
	Categories []string `json:"categories"`
	Replies    bool     `json:"replies"`
}

var contentModerationCategoryMap = map[string]string{
	"violence":               "violent",
	"violence/graphic":       "violent",
	"illicit/violent":        "violent",
	"harassment/threatening": "violent",
	"hate/threatening":       "violent",
	"illicit":                "non_violent_illegal_acts",
	"sexual":                 "sexual_content_or_sexual_acts",
	"sexual/minors":          "sexual_content_or_sexual_acts",
	"self-harm":              "suicide_and_self_harm",
	"self-harm/intent":       "suicide_and_self_harm",
	"self-harm/instructions": "suicide_and_self_harm",
	"harassment":             "unethical_acts",
	"hate":                   "unethical_acts",
}

var contentModerationAuditOptionKeys = []string{
	"prompt_audit.endpoints_secret",
	"prompt_audit.mode",
	"prompt_audit.output_mode",
	"prompt_audit.blocking_latest_turn_only",
	"prompt_audit.inspect_images",
	"prompt_audit.enabled_categories",
	"prompt_audit.all_groups",
	"prompt_audit.groups",
}

// MigrateContentModeration converts saved content-moderation request-plugin
// instances into native prompt_audit moderation endpoints and removes the
// retired plugin entries in one idempotent transaction.
func MigrateContentModeration() error {
	if DB == nil {
		return errors.New("database is not initialized")
	}
	changed := false
	migratedCount := 0
	err := DB.Transaction(func(tx *gorm.DB) error {
		var instancesOpt Option
		err := tx.Where(&Option{Key: request_plugin_setting.InstancesOption}).First(&instancesOpt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read option %s: %w", request_plugin_setting.InstancesOption, err)
		}
		if strings.TrimSpace(instancesOpt.Value) == "" {
			return nil
		}
		var instances []request_plugin_setting.Instance
		if err := common.UnmarshalJsonStr(instancesOpt.Value, &instances); err != nil {
			return fmt.Errorf("decode option %s: %w", request_plugin_setting.InstancesOption, err)
		}

		var modInstances []request_plugin_setting.Instance
		var remaining []request_plugin_setting.Instance
		for _, inst := range instances {
			if inst.Plugin == "content-moderation" {
				modInstances = append(modInstances, inst)
			} else {
				remaining = append(remaining, inst)
			}
		}
		if len(modInstances) == 0 {
			return nil
		}

		currentOptions, err := readPromptAuditOptionsTx(tx)
		if err != nil {
			return err
		}

		var endpoints []prompt_audit_setting.Endpoint
		if raw := strings.TrimSpace(currentOptions["prompt_audit.endpoints_secret"]); raw != "" {
			if err := common.UnmarshalJsonStr(raw, &endpoints); err != nil {
				return fmt.Errorf("decode option prompt_audit.endpoints_secret: %w", err)
			}
		}

		existingKeys := make(map[string]bool, len(endpoints))
		existingIDs := make(map[string]bool, len(endpoints))
		for _, ep := range endpoints {
			existingIDs[ep.ID] = true
			existingKeys[normalizeModerationBaseURL(ep.BaseURL)+"|"+ep.Model] = true
		}

		updates := make(map[string]string)
		anyEnabledWithURL := false
		anyReplies := false
		anyAllUser := false
		anyImagesTrue := false
		anyImagesFalse := false
		anyGlobal := false
		anyUnrestrictedCategories := false
		hasNonGlobalGroups := false
		var mergedGroups []string
		mappedCategorySet := map[string]bool{}

		for _, inst := range modInstances {
			var cfg contentModerationPluginConfig
			if len(inst.Config) > 0 {
				_ = common.Unmarshal(inst.Config, &cfg)
			}
			baseURL := normalizeModerationBaseURL(cfg.URL)
			if !inst.Enabled || baseURL == "" {
				continue
			}
			anyEnabledWithURL = true
			modelName := strings.TrimSpace(cfg.Model)
			if modelName == "" {
				modelName = prompt_audit_setting.DefaultModerationModel
			}
			if cfg.Replies {
				anyReplies = true
			}
			if strings.EqualFold(strings.TrimSpace(cfg.Scope), "all_user") {
				anyAllUser = true
			}
			if cfg.Images == nil || *cfg.Images {
				anyImagesTrue = true
			} else {
				anyImagesFalse = true
			}
			if inst.Global {
				anyGlobal = true
			} else if len(inst.Groups) > 0 {
				hasNonGlobalGroups = true
				for _, g := range inst.Groups {
					if g = strings.TrimSpace(g); g != "" && !slices.Contains(mergedGroups, g) {
						mergedGroups = append(mergedGroups, g)
					}
				}
			}
			if len(cfg.Categories) == 0 {
				anyUnrestrictedCategories = true
			} else {
				for _, rawCat := range cfg.Categories {
					if mapped, ok := contentModerationCategoryMap[strings.ToLower(strings.TrimSpace(rawCat))]; ok {
						mappedCategorySet[mapped] = true
					}
				}
			}

			dedupKey := baseURL + "|" + modelName
			if existingKeys[dedupKey] {
				continue
			}
			existingKeys[dedupKey] = true

			epID := ""
			for epID == "" || existingIDs[epID] {
				epID = "mod_" + strings.ToLower(rand.Text()[:8])
			}
			existingIDs[epID] = true

			epName := strings.TrimSpace(inst.Name)
			if epName == "" {
				epName = "Moderation"
			}
			directions := []string{"input"}
			if cfg.Replies {
				directions = append(directions, "output")
			}
			endpoints = append(endpoints, prompt_audit_setting.Endpoint{
				ID:          epID,
				Protocol:    prompt_audit_setting.EndpointProtocolModeration,
				Name:        epName,
				BaseURL:     baseURL,
				Token:       strings.TrimSpace(cfg.APIKey),
				Model:       modelName,
				TimeoutMS:   prompt_audit_setting.DefaultEndpointTimeoutMS,
				InputLimit:  prompt_audit_setting.DefaultEndpointInputLimit,
				Concurrency: prompt_audit_setting.DefaultEndpointConcurrency,
				Enabled:     true,
				Purpose:     prompt_audit_setting.EndpointPurposeClassify,
				Directions:  directions,
			})
			migratedCount++
		}

		if anyEnabledWithURL {
			encoded, err := common.Marshal(endpoints)
			if err != nil {
				return err
			}
			updates["prompt_audit.endpoints_secret"] = string(encoded)

			mode := strings.TrimSpace(currentOptions["prompt_audit.mode"])
			wasOff := mode == "" || mode == prompt_audit_setting.ModeOff
			if wasOff {
				updates["prompt_audit.mode"] = prompt_audit_setting.ModeBlocking
			}
			if anyReplies {
				outMode := strings.TrimSpace(currentOptions["prompt_audit.output_mode"])
				if outMode == "" || outMode == prompt_audit_setting.ModeOff {
					updates["prompt_audit.output_mode"] = prompt_audit_setting.ModeBlocking
				}
			}
			if anyAllUser {
				updates["prompt_audit.blocking_latest_turn_only"] = "false"
			}
			if anyImagesFalse && !anyImagesTrue {
				updates["prompt_audit.inspect_images"] = "false"
			}

			var mappedCategories []string
			for _, cat := range prompt_audit_setting.AllCategoryIDs {
				if mappedCategorySet[cat] {
					mappedCategories = append(mappedCategories, cat)
				}
			}
			if len(mappedCategories) > 0 {
				rawCats := strings.TrimSpace(currentOptions["prompt_audit.enabled_categories"])
				if rawCats == "" {
					if wasOff && !anyUnrestrictedCategories {
						if encodedCats, err := common.Marshal(mappedCategories); err == nil {
							updates["prompt_audit.enabled_categories"] = string(encodedCats)
						}
					}
				} else {
					var currentCats []string
					if err := common.UnmarshalJsonStr(rawCats, &currentCats); err == nil {
						for _, c := range mappedCategories {
							if !slices.Contains(currentCats, c) {
								currentCats = append(currentCats, c)
							}
						}
						if encodedCats, err := common.Marshal(currentCats); err == nil {
							updates["prompt_audit.enabled_categories"] = string(encodedCats)
						}
					}
				}
			}

			if hasNonGlobalGroups && len(mergedGroups) > 0 {
				allGroups := strings.TrimSpace(currentOptions["prompt_audit.all_groups"])
				if wasOff && !anyGlobal && (allGroups == "" || allGroups == "true") {
					updates["prompt_audit.all_groups"] = "false"
					if encodedGroups, err := common.Marshal(mergedGroups); err == nil {
						updates["prompt_audit.groups"] = string(encodedGroups)
					}
				} else if allGroups == "false" {
					var existingGroups []string
					if rawGroups := strings.TrimSpace(currentOptions["prompt_audit.groups"]); rawGroups != "" {
						_ = common.UnmarshalJsonStr(rawGroups, &existingGroups)
					}
					for _, g := range mergedGroups {
						if !slices.Contains(existingGroups, g) {
							existingGroups = append(existingGroups, g)
						}
					}
					if encodedGroups, err := common.Marshal(existingGroups); err == nil {
						updates["prompt_audit.groups"] = string(encodedGroups)
					}
				}
			}
		}

		for k, v := range updates {
			if err := tx.Save(&Option{Key: k, Value: v}).Error; err != nil {
				return fmt.Errorf("save option %s: %w", k, err)
			}
		}

		if remaining == nil {
			remaining = []request_plugin_setting.Instance{}
		}
		encodedRemaining, err := common.Marshal(remaining)
		if err != nil {
			return err
		}
		instancesOpt.Value = string(encodedRemaining)
		if err := tx.Save(&instancesOpt).Error; err != nil {
			return fmt.Errorf("write option %s: %w", request_plugin_setting.InstancesOption, err)
		}
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		BumpSyncTopic(SyncTopicOptions)
	}
	if migratedCount > 0 {
		common.SysLog(common.LogText("migrated %d content-moderation plugin instances to prompt_audit", migratedCount))
	}
	return nil
}

func readPromptAuditOptionsTx(tx *gorm.DB) (map[string]string, error) {
	res := make(map[string]string, len(contentModerationAuditOptionKeys))
	for _, key := range contentModerationAuditOptionKeys {
		var opt Option
		err := tx.Where(&Option{Key: key}).First(&opt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read option %s: %w", key, err)
		}
		res[opt.Key] = opt.Value
	}
	return res, nil
}

func normalizeModerationBaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	path := strings.TrimRight(parsed.Path, "/")
	for _, suffix := range []string{"/v1/moderations", "/moderations"} {
		if strings.HasSuffix(strings.ToLower(path), suffix) {
			path = path[:len(path)-len(suffix)]
			break
		}
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		path = "/v1"
	} else if !strings.HasSuffix(strings.ToLower(path), "/v1") {
		path += "/v1"
	}
	parsed.Path = path
	parsed.RawPath = ""
	return parsed.String()
}
