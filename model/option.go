package model

import (
	"errors"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/group_rate_limit_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Option struct {
	Key   string `json:"key" gorm:"primaryKey"`
	Value string `json:"value"`
}

var optionUpdateMu sync.Mutex

func AllOption() ([]*Option, error) {
	var options []*Option
	var err error
	err = DB.Find(&options).Error
	return options, err
}

func InitOptionMap() {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = make(map[string]string)

	// 添加原有的系统配置
	common.OptionMap["FileUploadPermission"] = strconv.Itoa(common.FileUploadPermission)
	common.OptionMap["FileDownloadPermission"] = strconv.Itoa(common.FileDownloadPermission)
	common.OptionMap["ImageUploadPermission"] = strconv.Itoa(common.ImageUploadPermission)
	common.OptionMap["ImageDownloadPermission"] = strconv.Itoa(common.ImageDownloadPermission)
	common.OptionMap["PasswordLoginEnabled"] = strconv.FormatBool(common.PasswordLoginEnabled)
	common.OptionMap["PasswordRegisterEnabled"] = strconv.FormatBool(common.PasswordRegisterEnabled)
	common.OptionMap["EmailVerificationEnabled"] = strconv.FormatBool(common.EmailVerificationEnabled)
	common.OptionMap["GitHubOAuthEnabled"] = strconv.FormatBool(common.GitHubOAuthEnabled)
	common.OptionMap["LinuxDOOAuthEnabled"] = strconv.FormatBool(common.LinuxDOOAuthEnabled)
	common.OptionMap["TelegramOAuthEnabled"] = strconv.FormatBool(common.TelegramOAuthEnabled)
	common.OptionMap["WeChatAuthEnabled"] = strconv.FormatBool(common.WeChatAuthEnabled)
	common.OptionMap["TurnstileCheckEnabled"] = strconv.FormatBool(common.TurnstileCheckEnabled)
	common.OptionMap["RegisterEnabled"] = strconv.FormatBool(common.RegisterEnabled)
	common.OptionMap["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	common.OptionMap["AutomaticEnableChannelEnabled"] = strconv.FormatBool(common.AutomaticEnableChannelEnabled)
	common.OptionMap["LogConsumeEnabled"] = strconv.FormatBool(common.LogConsumeEnabled)
	common.OptionMap["DisplayInCurrencyEnabled"] = strconv.FormatBool(common.DisplayInCurrencyEnabled)
	common.OptionMap["DisplayTokenStatEnabled"] = strconv.FormatBool(common.DisplayTokenStatEnabled)
	common.OptionMap["DrawingEnabled"] = strconv.FormatBool(common.DrawingEnabled)
	common.OptionMap["TaskEnabled"] = strconv.FormatBool(common.TaskEnabled)
	common.OptionMap["TaskPluginEnabled"] = strconv.FormatBool(constant.TaskPluginEnabled)
	jsplugin.DefaultRegistry.SetEnabled(constant.TaskPluginEnabled)
	common.OptionMap[setting.TaskPluginMarketplaceSourcesKey] = setting.TaskPluginMarketplaceSources2JsonString()
	common.OptionMap[setting.TaskPluginDisabledFactoryKeysKey] = "[]"
	jsplugin.DefaultRegistry.SetDisabledFactoryKeys(nil)
	common.OptionMap["DataExportEnabled"] = strconv.FormatBool(common.DataExportEnabled)
	common.OptionMap["ChannelDisableThreshold"] = strconv.FormatFloat(common.ChannelDisableThreshold, 'f', -1, 64)
	common.OptionMap["EmailDomainRestrictionEnabled"] = strconv.FormatBool(common.EmailDomainRestrictionEnabled)
	common.OptionMap["EmailAliasRestrictionEnabled"] = strconv.FormatBool(common.EmailAliasRestrictionEnabled)
	common.OptionMap["EmailDomainWhitelist"] = strings.Join(common.EmailDomainWhitelist, ",")
	common.OptionMap["SMTPServer"] = ""
	common.OptionMap["EmailProvider"] = "smtp"
	common.OptionMap["ResendApiKey"] = ""
	common.OptionMap["ResendFrom"] = ""
	common.OptionMap["SMTPFrom"] = ""
	common.OptionMap["SMTPPort"] = strconv.Itoa(common.SMTPPort)
	common.OptionMap["SMTPAccount"] = ""
	common.OptionMap["SMTPToken"] = ""
	common.OptionMap["SMTPSSLEnabled"] = strconv.FormatBool(common.SMTPSSLEnabled)
	common.OptionMap["SMTPStartTLSEnabled"] = strconv.FormatBool(common.SMTPStartTLSEnabled)
	common.OptionMap["SMTPInsecureSkipVerify"] = strconv.FormatBool(common.SMTPInsecureSkipVerify)
	common.OptionMap["SMTPForceAuthLogin"] = strconv.FormatBool(common.SMTPForceAuthLogin)
	common.OptionMap["Notice"] = ""
	common.OptionMap["About"] = ""
	common.OptionMap["HomePageContent"] = ""
	common.OptionMap["Footer"] = common.Footer
	common.OptionMap["SystemName"] = common.SystemName
	common.OptionMap["Logo"] = common.Logo
	common.OptionMap["ServerAddress"] = ""
	common.OptionMap["TaskPublicAddress"] = system_setting.TaskPublicAddress
	common.OptionMap["WorkerUrl"] = system_setting.WorkerUrl
	common.OptionMap["WorkerValidKey"] = system_setting.WorkerValidKey
	common.OptionMap["WorkerAllowHttpImageRequestEnabled"] = strconv.FormatBool(system_setting.WorkerAllowHttpImageRequestEnabled)
	common.OptionMap["PayAddress"] = ""
	common.OptionMap["CustomCallbackAddress"] = ""
	common.OptionMap["EpayId"] = ""
	common.OptionMap["EpayKey"] = ""
	common.OptionMap["Price"] = strconv.FormatFloat(operation_setting.GetPrice(), 'f', -1, 64)
	common.OptionMap["USDExchangeRate"] = strconv.FormatFloat(operation_setting.GetUSDExchangeRate(), 'f', -1, 64)
	common.OptionMap["MinTopUp"] = strconv.Itoa(operation_setting.GetMinTopUp())
	common.OptionMap["StripeMinTopUp"] = strconv.Itoa(setting.StripeMinTopUp)
	common.OptionMap["StripeApiSecret"] = setting.StripeApiSecret
	common.OptionMap["StripeWebhookSecret"] = setting.StripeWebhookSecret
	common.OptionMap["StripePriceId"] = setting.StripePriceId
	common.OptionMap["StripeUnitPrice"] = strconv.FormatFloat(setting.StripeUnitPrice, 'f', -1, 64)
	common.OptionMap["StripePromotionCodesEnabled"] = strconv.FormatBool(setting.StripePromotionCodesEnabled)
	common.OptionMap["CreemApiKey"] = setting.CreemApiKey
	common.OptionMap["CreemProducts"] = setting.CreemProducts
	common.OptionMap["CreemTestMode"] = strconv.FormatBool(setting.CreemTestMode)
	common.OptionMap["CreemWebhookSecret"] = setting.CreemWebhookSecret
	common.OptionMap["WaffoEnabled"] = strconv.FormatBool(setting.WaffoEnabled)
	common.OptionMap["WaffoApiKey"] = setting.WaffoApiKey
	common.OptionMap["WaffoPrivateKey"] = setting.WaffoPrivateKey
	common.OptionMap["WaffoPublicCert"] = setting.WaffoPublicCert
	common.OptionMap["WaffoSandboxPublicCert"] = setting.WaffoSandboxPublicCert
	common.OptionMap["WaffoSandboxApiKey"] = setting.WaffoSandboxApiKey
	common.OptionMap["WaffoSandboxPrivateKey"] = setting.WaffoSandboxPrivateKey
	common.OptionMap["WaffoSandbox"] = strconv.FormatBool(setting.WaffoSandbox)
	common.OptionMap["WaffoMerchantId"] = setting.WaffoMerchantId
	common.OptionMap["WaffoNotifyUrl"] = setting.WaffoNotifyUrl
	common.OptionMap["WaffoReturnUrl"] = setting.WaffoReturnUrl
	common.OptionMap["WaffoSubscriptionReturnUrl"] = setting.WaffoSubscriptionReturnUrl
	common.OptionMap["WaffoCurrency"] = setting.WaffoCurrency
	common.OptionMap["WaffoUnitPrice"] = strconv.FormatFloat(setting.WaffoUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoMinTopUp"] = strconv.Itoa(setting.WaffoMinTopUp)
	common.OptionMap["WaffoPayMethods"] = setting.WaffoPayMethods2JsonString()
	common.OptionMap["WaffoPancakeMerchantID"] = setting.WaffoPancakeMerchantID
	common.OptionMap["WaffoPancakePrivateKey"] = setting.WaffoPancakePrivateKey
	common.OptionMap["WaffoPancakeReturnURL"] = setting.WaffoPancakeReturnURL
	common.OptionMap["WaffoPancakeUnitPrice"] = strconv.FormatFloat(setting.WaffoPancakeUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoPancakeMinTopUp"] = strconv.Itoa(setting.WaffoPancakeMinTopUp)
	common.OptionMap["WaffoPancakeStoreID"] = setting.WaffoPancakeStoreID
	common.OptionMap["WaffoPancakeProductID"] = setting.WaffoPancakeProductID
	common.OptionMap["TopupGroupRatio"] = common.TopupGroupRatio2JSONString()
	common.OptionMap["Chats"] = setting.Chats2JsonString()
	common.OptionMap["AutoGroups"] = setting.AutoGroups2JsonString()
	common.OptionMap["DefaultUseAutoGroup"] = strconv.FormatBool(setting.DefaultUseAutoGroup)
	common.OptionMap["MaxTokenAutoGroups"] = strconv.Itoa(setting.GetMaxTokenAutoGroups())
	common.OptionMap["PayMethods"] = operation_setting.PayMethods2JsonString()
	common.OptionMap["GitHubClientId"] = ""
	common.OptionMap["GitHubClientSecret"] = ""
	common.OptionMap["TelegramBotToken"] = ""
	common.OptionMap["TelegramBotName"] = ""
	common.OptionMap["WeChatServerAddress"] = ""
	common.OptionMap["WeChatServerToken"] = ""
	common.OptionMap["WeChatAccountQRCodeImageURL"] = ""
	common.OptionMap["TurnstileSiteKey"] = ""
	common.OptionMap["TurnstileSecretKey"] = ""
	common.OptionMap["QuotaForNewUser"] = strconv.Itoa(common.QuotaForNewUser)
	common.OptionMap["QuotaForInviter"] = strconv.Itoa(common.QuotaForInviter)
	common.OptionMap["QuotaForInvitee"] = strconv.Itoa(common.QuotaForInvitee)
	common.OptionMap["QuotaRemindEnabled"] = strconv.FormatBool(common.QuotaRemindEnabled)
	common.OptionMap["QuotaRemindThreshold"] = strconv.Itoa(common.QuotaRemindThreshold)
	common.OptionMap["PreConsumedQuota"] = strconv.Itoa(common.PreConsumedQuota)
	common.OptionMap["ModelRequestRateLimitCount"] = strconv.Itoa(setting.ModelRequestRateLimitCount)
	common.OptionMap["ModelRequestRateLimitDurationMinutes"] = strconv.Itoa(setting.ModelRequestRateLimitDurationMinutes)
	common.OptionMap["ModelRequestRateLimitSuccessCount"] = strconv.Itoa(setting.ModelRequestRateLimitSuccessCount)
	common.OptionMap["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	common.OptionMap["ModelRatio"] = ratio_setting.ModelRatio2JSONString()
	common.OptionMap["ModelPrice"] = ratio_setting.ModelPrice2JSONString()
	common.OptionMap["CacheRatio"] = ratio_setting.CacheRatio2JSONString()
	common.OptionMap["CreateCacheRatio"] = ratio_setting.CreateCacheRatio2JSONString()
	common.OptionMap["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	common.OptionMap["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMap["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	common.OptionMap["CompletionRatio"] = ratio_setting.CompletionRatio2JSONString()
	common.OptionMap["ImageRatio"] = ratio_setting.ImageRatio2JSONString()
	common.OptionMap["AudioRatio"] = ratio_setting.AudioRatio2JSONString()
	common.OptionMap["AudioCompletionRatio"] = ratio_setting.AudioCompletionRatio2JSONString()
	common.OptionMap["TopUpLink"] = common.TopUpLink
	//common.OptionMap["ChatLink"] = common.ChatLink
	//common.OptionMap["ChatLink2"] = common.ChatLink2
	common.OptionMap["QuotaPerUnit"] = strconv.FormatFloat(common.GetQuotaPerUnit(), 'f', -1, 64)
	common.OptionMap["RetryTimes"] = strconv.Itoa(common.RetryTimes)
	common.OptionMap["DataExportInterval"] = strconv.Itoa(common.DataExportInterval)
	common.OptionMap["DataExportDefaultTime"] = common.DataExportDefaultTime
	common.OptionMap["DefaultCollapseSidebar"] = strconv.FormatBool(common.DefaultCollapseSidebar)
	common.OptionMap["MjNotifyEnabled"] = strconv.FormatBool(setting.MjNotifyEnabled)
	common.OptionMap["MjAccountFilterEnabled"] = strconv.FormatBool(setting.MjAccountFilterEnabled)
	common.OptionMap["MjModeClearEnabled"] = strconv.FormatBool(setting.MjModeClearEnabled)
	common.OptionMap["MjForwardUrlEnabled"] = strconv.FormatBool(setting.MjForwardUrlEnabled)
	common.OptionMap["MjActionCheckSuccessEnabled"] = strconv.FormatBool(setting.MjActionCheckSuccessEnabled)
	common.OptionMap["DemoSiteEnabled"] = strconv.FormatBool(operation_setting.DemoSiteEnabled)
	common.OptionMap["SelfUseModeEnabled"] = strconv.FormatBool(operation_setting.SelfUseModeEnabled)
	common.OptionMap["ModelRequestRateLimitEnabled"] = strconv.FormatBool(setting.ModelRequestRateLimitEnabled)
	common.OptionMap["AutomaticDisableKeywords"] = operation_setting.AutomaticDisableKeywordsToString()
	common.OptionMap["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	common.OptionMap["AutomaticRetryStatusCodes"] = operation_setting.AutomaticRetryStatusCodesToString()
	common.OptionMap["ExposeRatioEnabled"] = strconv.FormatBool(ratio_setting.IsExposeRatioEnabled())

	// 自动添加所有注册的模型配置
	modelConfigs := config.GlobalConfig.ExportAllConfigs()
	maps.Copy(common.OptionMap, modelConfigs)

	common.OptionMapRWMutex.Unlock()
	if err := LoadOptionsFromDatabase(); err != nil {
		common.SysError(common.LogText("failed to load options from database: %s", err.Error()))
	}
}

func loadOptionsFromDatabase() {
	if err := LoadOptionsFromDatabase(); err != nil {
		common.SysLog("failed to load options from database: " + err.Error())
	}
}

// publishPersistedOptions groups modular settings before validation so a
// valid multi-field config never depends on database row order.
func publishPersistedOptions(options []*Option) {
	values := make(map[string]string, len(options))
	pricingValues := make(map[string]string)
	requestPolicyOptionMutex.Lock()
	defer requestPolicyOptionMutex.Unlock()
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	defer func() {
		if err := refreshRequestPolicySnapshot(); err != nil {
			common.SysError(common.LogText("invalid request policy: %s", err.Error()))
		}
	}()
	passkeyOptions := make(map[string]string)
	for _, option := range options {
		if IsPasskeyDomainOption(option.Key) {
			passkeyOptions[option.Key] = option.Value
			continue
		}
		values[option.Key] = option.Value
		if ratio_setting.IsPricingOptionKey(option.Key) {
			pricingValues[option.Key] = option.Value
		}
	}
	normalizeGroupRatioOptionKeys(values)
	if _, hasProviderGroups := values[account_pool_setting.ProviderGroupsOptionKey]; !hasProviderGroups {
		if legacyValue, hasLegacyGroups := values[account_pool_setting.LegacyAllowedGroupsOptionKey]; hasLegacyGroups {
			var legacyGroups []string
			if err := common.UnmarshalJsonStr(legacyValue, &legacyGroups); err != nil {
				common.SysLog("failed to migrate legacy account pool groups: " + err.Error())
			} else if encoded, err := common.Marshal(map[string][]string{
				account_pool_setting.ProviderCodex: legacyGroups,
			}); err != nil {
				common.SysLog("failed to encode legacy account pool groups: " + err.Error())
			} else {
				values[account_pool_setting.ProviderGroupsOptionKey] = string(encoded)
			}
		}
	}

	configValues := make(map[string]map[string]string)
	for key, value := range values {
		if ratio_setting.IsPricingOptionKey(key) {
			continue
		}
		parts := strings.SplitN(key, ".", 2)
		if len(parts) != 2 {
			continue
		}
		if configValues[parts[0]] == nil {
			configValues[parts[0]] = make(map[string]string)
		}
		configValues[parts[0]][parts[1]] = value
	}

	handledConfigNames := make(map[string]struct{})
	configNames := make([]string, 0, len(configValues))
	for configName := range configValues {
		configNames = append(configNames, configName)
	}
	sort.Strings(configNames)
	for _, configName := range configNames {
		handled, err := config.GlobalConfig.UpdateFromDB(configName, configValues[configName])
		if !handled {
			continue
		}
		handledConfigNames[configName] = struct{}{}
		if err != nil {
			common.SysLog("failed to update config " + configName + ": " + err.Error())
			continue
		}
		common.OptionMapRWMutex.Lock()
		if common.OptionMap == nil {
			common.OptionMap = make(map[string]string)
		}
		for field, value := range configValues[configName] {
			common.OptionMap[configName+"."+field] = value
		}
		common.OptionMapRWMutex.Unlock()
		afterConfigUpdate(configName)
	}

	for _, key := range sortedOptionKeys(values) {
		if ratio_setting.IsPricingOptionKey(key) {
			continue
		}
		parts := strings.SplitN(key, ".", 2)
		if len(parts) == 2 {
			if _, handled := handledConfigNames[parts[0]]; handled {
				continue
			}
		}
		if err := updateOptionMapFromDB(key, values[key]); err != nil {
			common.SysLog("failed to update option map: " + err.Error())
		}
	}
	if err := publishPricingOptions(pricingValues); err != nil {
		common.SysLog("failed to update pricing option maps: " + err.Error())
	}
	applyPasskeyDomainOptions(passkeyOptions)
	if err := SyncGroupRegistryFromSettings(); err != nil {
		common.SysLog(common.LogText("failed to synchronize group registry: %s", err.Error()))
	}
}

// LoadOptionsFromDatabase applies every stored option. A failed read keeps
// the options in memory as they are.
func LoadOptionsFromDatabase() error {
	optionUpdateMu.Lock()
	defer optionUpdateMu.Unlock()
	options, err := AllOption()
	if err != nil {
		return err
	}
	options, err = migrateLegacyRequestPluginInstances(options)
	if err != nil {
		return err
	}
	publishPersistedOptions(options)
	return nil
}

func migrateLegacyRequestPluginInstances(options []*Option) ([]*Option, error) {
	common.OptionMapRWMutex.RLock()
	optionMapInitialized := len(common.OptionMap) > 0
	common.OptionMapRWMutex.RUnlock()
	if !optionMapInitialized {
		// Tests and node-sync replay use an intentionally empty option map and
		// must apply exactly the rows received from the other node.
		return options, nil
	}
	defaults := request_plugin_setting.LegacyBuiltInInstances()
	requestDefaults := request_plugin_setting.DefaultRequestPluginInstances()
	if err := DB.Transaction(func(tx *gorm.DB) error {
		markerInsert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: request_plugin_setting.LegacyMigrationOption, Value: "[]"})
		if markerInsert.Error != nil {
			return markerInsert.Error
		}
		defaultMarkerInsert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: request_plugin_setting.DefaultMigrationOption, Value: "[]"})
		if defaultMarkerInsert.Error != nil {
			return defaultMarkerInsert.Error
		}
		var markerRow Option
		if err := lockForUpdate(tx).Where(&Option{Key: request_plugin_setting.LegacyMigrationOption}).First(&markerRow).Error; err != nil {
			return err
		}
		var defaultMarkerRow Option
		if err := lockForUpdate(tx).Where(&Option{Key: request_plugin_setting.DefaultMigrationOption}).First(&defaultMarkerRow).Error; err != nil {
			return err
		}
		var migrated []string
		if err := common.UnmarshalJsonStr(markerRow.Value, &migrated); err != nil {
			return fmt.Errorf("decode native request plugin migration markers: %w", err)
		}
		var defaultMigrated []string
		if err := common.UnmarshalJsonStr(defaultMarkerRow.Value, &defaultMigrated); err != nil {
			return fmt.Errorf("decode default request plugin migration markers: %w", err)
		}
		markerSet := make(map[string]struct{}, len(migrated))
		for _, key := range migrated {
			markerSet[key] = struct{}{}
		}
		defaultMarkerSet := make(map[string]struct{}, len(defaultMigrated))
		for _, key := range defaultMigrated {
			defaultMarkerSet[key] = struct{}{}
		}

		instances := []request_plugin_setting.Instance{}
		var stored Option
		storedErr := lockForUpdate(tx).Where(&Option{Key: request_plugin_setting.InstancesOption}).First(&stored).Error
		if storedErr != nil && !errors.Is(storedErr, gorm.ErrRecordNotFound) {
			return storedErr
		}
		if storedErr == nil {
			if err := common.UnmarshalJsonStr(stored.Value, &instances); err != nil {
				return fmt.Errorf("decode request plugin instances before native plugin migration: %w", err)
			}
		}
		for index := range instances {
			switch {
			case instances[index].ID == "native_prompt_audit" && instances[index].Name == "Prompt audit":
				instances[index].Name = "Content moderation"
			case instances[index].ID == "native_prompt_wordlists" && instances[index].Name == "Prompt wordlists":
				instances[index].Name = "Sensitive words"
			case instances[index].Plugin == "request-filter" && instances[index].Name == "敏感词":
				instances[index].Name = "请求过滤"
			case instances[index].Plugin == "request-filter" && instances[index].Name == "Sensitive words":
				instances[index].Name = "Request filter"
			}
		}
		seen := make(map[string]struct{}, len(instances))
		for _, instance := range instances {
			seen[instance.Plugin] = struct{}{}
		}
		migrationAdded := false
		for _, instance := range defaults {
			if _, exists := markerSet[instance.Plugin]; exists {
				continue
			}
			if _, exists := seen[instance.Plugin]; !exists {
				instances = append(instances, instance)
				seen[instance.Plugin] = struct{}{}
			}
			markerSet[instance.Plugin] = struct{}{}
			migrated = append(migrated, instance.Plugin)
			migrationAdded = true
		}
		defaultMigrationAdded := false
		for _, instance := range requestDefaults {
			if _, exists := defaultMarkerSet[instance.Plugin]; exists {
				continue
			}
			if _, exists := seen[instance.Plugin]; !exists {
				instances = append(instances, instance)
				seen[instance.Plugin] = struct{}{}
			}
			defaultMarkerSet[instance.Plugin] = struct{}{}
			defaultMigrated = append(defaultMigrated, instance.Plugin)
			defaultMigrationAdded = true
		}
		if migrationAdded {
			sort.Strings(migrated)
			encodedMarkers, err := common.Marshal(migrated)
			if err != nil {
				return err
			}
			if err = tx.Model(&Option{}).Where(&Option{Key: request_plugin_setting.LegacyMigrationOption}).Update("value", string(encodedMarkers)).Error; err != nil {
				return err
			}
		}
		if defaultMigrationAdded {
			sort.Strings(defaultMigrated)
			encodedMarkers, err := common.Marshal(defaultMigrated)
			if err != nil {
				return err
			}
			if err = tx.Model(&Option{}).Where(&Option{Key: request_plugin_setting.DefaultMigrationOption}).Update("value", string(encodedMarkers)).Error; err != nil {
				return err
			}
		}
		encoded, err := common.Marshal(instances)
		if err != nil {
			return err
		}
		if storedErr == nil {
			if stored.Value == string(encoded) {
				return nil
			}
			return tx.Model(&Option{}).Where(&Option{Key: request_plugin_setting.InstancesOption}).Update("value", string(encoded)).Error
		}
		return tx.Create(&Option{Key: request_plugin_setting.InstancesOption, Value: string(encoded)}).Error
	}); err != nil {
		return options, err
	}
	options, err := AllOption()
	if err != nil {
		return options, err
	}
	return options, nil
}

func SyncOptions(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog(common.LogText("syncing options from database"))
		if err := LoadOptionsFromDatabase(); err != nil {
			common.SysError(common.LogText("failed to load options from database: %s", err.Error()))
		}
	}
}

func validateOptionValue(key string, value string) error {
	if key == legacyAccessTokenRetireAtKey {
		return errLegacyRetireAtReadOnly
	}
	if err := operation_setting.ValidateQuotaOption(key, value); err != nil {
		return err
	}
	if err := operation_setting.ValidateEpaySignOption(key, value); err != nil {
		return err
	}
	if err := operation_setting.ValidateModelSquareOption(key, value); err != nil {
		return err
	}
	if key == "EmailProvider" || key == "ResendApiKey" || key == "ResendFrom" {
		if key == "EmailProvider" && value != "smtp" && value != "resend" {
			return common.NewMessage("Email sending method must be SMTP or Resend")
		}
		common.OptionMapRWMutex.RLock()
		settings := map[string]string{
			"EmailProvider": common.OptionMap["EmailProvider"],
			"ResendApiKey":  common.OptionMap["ResendApiKey"],
			"ResendFrom":    common.OptionMap["ResendFrom"],
		}
		common.OptionMapRWMutex.RUnlock()
		settings[key] = value
		// While Resend is the active method, a change must keep settings it can
		// send with. Inactive drafts are checked when Resend is turned on.
		if settings["EmailProvider"] == "resend" {
			return common.ValidateResendConfiguration(settings["ResendApiKey"], settings["ResendFrom"])
		}
	}
	if key == "ResendKeyConfigured" {
		return common.NewMessage("Resend key configuration status is read-only")
	}
	if key == operation_setting.ToolPriceOptionKey {
		return operation_setting.ValidateToolPricesJSON(value)
	}
	if key == operation_setting.ChannelTestConcurrencyOptionKey {
		return operation_setting.ValidateChannelTestConcurrency(value)
	}
	if key == operation_setting.LogMaxRangeDaysOptionKey {
		return operation_setting.ValidateLogMaxRangeDays(value)
	}
	if key == operation_setting.SystemTaskRetentionDaysOptionKey {
		return operation_setting.ValidateSystemTaskRetentionDays(value)
	}
	if key == "MaxTokenAutoGroups" {
		return setting.ValidateMaxTokenAutoGroups(value)
	}
	return nil
}

func UpdateOption(key string, value string) error {
	if IsRequestPolicyOption(key) {
		return UpdateRequestPolicyOptions(map[string]string{key: value})
	}
	if IsPasskeyDomainOption(key) {
		_, err := UpdatePasskeyDomainOptions(map[string]string{key: value}, false, "")
		return err
	}
	if IsModelPricingOption(key) {
		return UpdateModelPricingOptions(map[string]string{key: value})
	}
	return UpdateOptionsBulk(map[string]string{key: value})
}

// UpdateOptionsBulk persists all database values in one transaction. Pricing
// options are additionally published as one immutable runtime snapshot.
func UpdateOptionsBulk(values map[string]string) error {
	_, err := updateOptionsBulk(values, false, "")
	return err
}

func updateOptionsBulk(values map[string]string, preview bool, confirmation string) (*PasskeyDomainChange, error) {
	if len(values) == 0 {
		return nil, nil
	}
	optionUpdateMu.Lock()
	defer optionUpdateMu.Unlock()
	values = maps.Clone(values)
	normalizeGroupRatioOptionKeys(values)

	pricingValues := pricingOptionsFrom(values)
	if err := ratio_setting.ValidatePricingOptionsByJSONString(pricingValues); err != nil {
		return nil, err
	}
	configValues := make(map[string]map[string]string)
	for key, value := range values {
		parts := strings.SplitN(key, ".", 2)
		if len(parts) != 2 {
			continue
		}
		if configValues[parts[0]] == nil {
			configValues[parts[0]] = make(map[string]string)
		}
		configValues[parts[0]][parts[1]] = value
	}
	handledConfigNames := make(map[string]struct{})
	for configName, fields := range configValues {
		if configName == "payment_setting" {
			if err := operation_setting.ValidateEpaySignOptionsUpdate(fields); err != nil {
				return nil, err
			}
		}
		handled, err := config.GlobalConfig.ValidateUpdate(configName, fields)
		if err != nil {
			return nil, err
		}
		if handled {
			handledConfigNames[configName] = struct{}{}
		}
	}
	for _, key := range sortedOptionKeys(values) {
		if ratio_setting.IsPricingOptionKey(key) {
			continue
		}
		parts := strings.SplitN(key, ".", 2)
		if len(parts) == 2 {
			if _, handled := handledConfigNames[parts[0]]; handled {
				continue
			}
		}
		if err := validateLegacyOptionUpdate(key, values[key]); err != nil {
			return nil, err
		}
	}
	var policySnapshot *RequestPolicySnapshot
	for key := range values {
		if IsRequestPolicyOption(key) {
			requestPolicyOptionMutex.Lock()
			defer requestPolicyOptionMutex.Unlock()
			options := maps.Clone(CurrentRequestPolicy().Options)
			for key, value := range values {
				if IsRequestPolicyOption(key) {
					options[key] = value
				}
			}
			var err error
			policySnapshot, err = BuildRequestPolicy(options)
			if err != nil {
				return nil, err
			}
			break
		}
	}

	// Legacy GroupRatio options can import groups, but group deletion must run
	// through the registry so live references are rewritten transactionally.
	_, changesGroupRatios := values["GroupRatio"]
	_, changesGroupOverrides := values["GroupGroupRatio"]
	_, changesGroupDescriptions := values["UserUsableGroups"]

	var passkeyChange *PasskeyDomainChange
	hasPasskeyChange := false
	for key := range values {
		if IsPasskeyDomainOption(key) {
			hasPasskeyChange = true
			passkeyOptionMutex.Lock()
			defer passkeyOptionMutex.Unlock()
			break
		}
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		registry := (changesGroupRatios || changesGroupOverrides || changesGroupDescriptions) && tx.Migrator().HasTable(&Group{})
		if registry {
			if err := lockGroupSettingsWithTx(tx); err != nil {
				return err
			}
		}
		if rawInstances, changesRequestPluginInstances := values[request_plugin_setting.InstancesOption]; changesRequestPluginInstances {
			var instances []request_plugin_setting.Instance
			if err := common.UnmarshalJsonStr(rawInstances, &instances); err != nil {
				return err
			}
			groups := make([]string, 0)
			for _, instance := range instances {
				groups = append(groups, instance.Groups...)
			}
			if err := lockGroupNamesWithTx(tx, groups); err != nil {
				return err
			}
		}
		if hasPasskeyChange {
			var err error
			passkeyChange, err = preparePasskeyDomainOptions(tx, values, preview, confirmation)
			if err != nil {
				return err
			}
		}
		if changesGroupRatios {
			var next map[string]float64
			if err := common.UnmarshalJsonStr(values["GroupRatio"], &next); err != nil {
				return err
			}
			current, err := readGroupOptionWithTx(tx, "GroupRatio", ratio_setting.GetGroupRatioCopy())
			if err != nil {
				return err
			}
			for group := range current {
				if _, kept := next[group]; !kept {
					return ErrGroupRemovalRequiresRegistry
				}
			}
		}
		if changesGroupDescriptions {
			var next map[string]string
			if err := common.UnmarshalJsonStr(values["UserUsableGroups"], &next); err != nil {
				return err
			}
			current, err := readGroupOptionWithTx(tx, "UserUsableGroups", setting.GetUserUsableGroupsCopy())
			if err != nil {
				return err
			}
			removed := make([]string, 0)
			for group := range current {
				if _, kept := next[group]; !kept {
					removed = append(removed, group)
				}
			}
			if err := ensureNoActiveSubscriptionsForGroupsWithTx(tx, removed); err != nil {
				return err
			}
		}
		if err := SnapshotChangedTaskGroupRatiosWithTx(tx, values); err != nil {
			return err
		}
		if err := persistOptionsWithTx(tx, values); err != nil {
			return err
		}
		if changesGroupRatios && registry {
			return syncGroupRegistryWithTx(tx)
		}
		return nil
	})
	if errors.Is(err, errPasskeyDomainPreview) {
		return passkeyChange, nil
	}
	if err != nil {
		return passkeyChange, err
	}
	BumpSyncTopic(SyncTopicOptions)
	// Trust settings were normalized while holding the database locks. Publish
	// that complete domain set, rather than the unnormalized config input.
	if hasPasskeyChange {
		applyPasskeyDomainOptions(values)
		for key, value := range values {
			if strings.HasPrefix(key, "passkey.") {
				if configValues["passkey"] == nil {
					configValues["passkey"] = make(map[string]string)
				}
				configValues["passkey"][strings.TrimPrefix(key, "passkey.")] = value
			}
		}
	}
	configNames := make([]string, 0, len(handledConfigNames))
	for configName := range handledConfigNames {
		configNames = append(configNames, configName)
	}
	sort.Strings(configNames)
	for _, configName := range configNames {
		handled, err := config.GlobalConfig.Update(configName, configValues[configName])
		if err != nil {
			return passkeyChange, err
		}
		if !handled {
			return passkeyChange, fmt.Errorf("config %s was unregistered during update", configName)
		}
		afterConfigUpdate(configName)
	}
	for _, key := range sortedOptionKeys(values) {
		if ratio_setting.IsPricingOptionKey(key) {
			continue
		}
		parts := strings.SplitN(key, ".", 2)
		if len(parts) == 2 {
			if _, handled := handledConfigNames[parts[0]]; handled {
				common.OptionMapRWMutex.Lock()
				common.OptionMap[key] = values[key]
				common.OptionMapRWMutex.Unlock()
				continue
			}
		}
		if err := updateOptionMap(key, values[key]); err != nil {
			return passkeyChange, err
		}
	}
	if err := publishPricingOptions(pricingValues); err != nil {
		return passkeyChange, err
	}
	if policySnapshot != nil {
		requestPolicySnapshot.Store(policySnapshot)
	}
	return passkeyChange, nil
}

// The legacy and modular option names address the same group ratio maps.
// Always persist and publish the canonical keys used by the registry.
func normalizeGroupRatioOptionKeys(values map[string]string) {
	for canonical, alias := range map[string]string{
		"GroupRatio":      "group_ratio_setting.group_ratio",
		"GroupGroupRatio": "group_ratio_setting.group_group_ratio",
	} {
		if value, exists := values[alias]; exists {
			if _, canonicalExists := values[canonical]; !canonicalExists {
				values[canonical] = value
			}
			delete(values, alias)
		}
	}
}

func UpdateClientPolicySetting(setting operation_setting.ClientPolicySetting) error {
	optionUpdateMu.Lock()
	defer optionUpdateMu.Unlock()

	if setting.Enabled == nil {
		enabled := operation_setting.GetClientPolicySettingSnapshot().IsEnabled()
		setting.Enabled = &enabled
	}
	prepared, err := operation_setting.PrepareClientPolicySetting(setting)
	if err != nil {
		return err
	}
	rulesJSON, err := common.Marshal(prepared.Rules)
	if err != nil {
		return err
	}
	policiesJSON, err := common.Marshal(prepared.GroupPolicies)
	if err != nil {
		return err
	}
	values := map[string]string{
		operation_setting.ClientPolicyEnabledOptionKey: strconv.FormatBool(prepared.IsEnabled()),
		operation_setting.ClientPolicyRulesOptionKey:   string(rulesJSON),
		operation_setting.ClientPolicyGroupsOptionKey:  string(policiesJSON),
	}

	if err := DB.Transaction(func(tx *gorm.DB) error {
		groups := make([]string, 0, len(prepared.GroupPolicies))
		for group := range prepared.GroupPolicies {
			groups = append(groups, group)
		}
		// Validate and lock references after acquiring the option update lock.
		// A group rename rewrites this option under the same lock, so checking
		// here prevents a policy prepared against the old registry from restoring
		// stale group names after that rename commits.
		if err := lockGroupNamesWithTx(tx, groups); err != nil {
			return err
		}
		return persistOptionsWithTx(tx, values)
	}); err != nil {
		return err
	}

	if err := operation_setting.PublishClientPolicySetting(prepared); err != nil {
		return err
	}
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	for key, value := range values {
		common.OptionMap[key] = value
	}
	common.OptionMapRWMutex.Unlock()
	BumpSyncTopic(SyncTopicOptions)
	return nil
}

func UpdateGroupRateLimitOptions(
	memberEnabled bool,
	sharedPoolEnabled bool,
	requestCountLimits map[string][2]int,
	policies map[string]group_rate_limit_setting.GroupPolicy,
	newUserSettings ...group_rate_limit_setting.NewUserSettings,
) error {
	if requestCountLimits == nil {
		requestCountLimits = map[string][2]int{}
	}
	if policies == nil {
		policies = map[string]group_rate_limit_setting.GroupPolicy{}
	}
	candidateSetting := group_rate_limit_setting.Setting{
		MemberEnabled:     memberEnabled,
		SharedPoolEnabled: sharedPoolEnabled,
		Policies:          policies,
	}
	if current := group_rate_limit_setting.GetSettingSnapshot(); current != nil {
		candidateSetting.RegistrationCodeRequired = current.RegistrationCodeRequired
		candidateSetting.DefaultNewUserRPMLimit = current.DefaultNewUserRPMLimit
		candidateSetting.DefaultNewUserConcurrencyLimit = current.DefaultNewUserConcurrencyLimit
	}
	if len(newUserSettings) > 0 {
		candidateSetting.RegistrationCodeRequired = newUserSettings[0].RegistrationCodeRequired
		candidateSetting.DefaultNewUserRPMLimit = newUserSettings[0].DefaultNewUserRPMLimit
		candidateSetting.DefaultNewUserConcurrencyLimit = newUserSettings[0].DefaultNewUserConcurrencyLimit
	}
	prepared, err := group_rate_limit_setting.PrepareSetting(candidateSetting)
	if err != nil {
		return err
	}
	requestCountJSON, err := common.Marshal(requestCountLimits)
	if err != nil {
		return err
	}
	if err := setting.CheckModelRequestRateLimitGroup(string(requestCountJSON)); err != nil {
		return err
	}
	policiesJSON, err := common.Marshal(prepared.Policies)
	if err != nil {
		return err
	}
	return UpdateOptionsBulk(map[string]string{
		"ModelRequestRateLimitGroup":                                string(requestCountJSON),
		group_rate_limit_setting.MemberEnabledOptionKey:             strconv.FormatBool(prepared.MemberEnabled),
		group_rate_limit_setting.SharedPoolEnabledOptionKey:         strconv.FormatBool(prepared.SharedPoolEnabled),
		group_rate_limit_setting.PoliciesOptionKey:                  string(policiesJSON),
		group_rate_limit_setting.RegistrationCodeRequiredOptionKey:  strconv.FormatBool(prepared.RegistrationCodeRequired),
		group_rate_limit_setting.DefaultNewUserRPMOptionKey:         strconv.Itoa(prepared.DefaultNewUserRPMLimit),
		group_rate_limit_setting.DefaultNewUserConcurrencyOptionKey: strconv.Itoa(prepared.DefaultNewUserConcurrencyLimit),
	})
}

func sortedOptionKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func pricingOptionsFrom(values map[string]string) map[string]string {
	pricingValues := make(map[string]string)
	for key, value := range values {
		if ratio_setting.IsPricingOptionKey(key) {
			pricingValues[key] = value
		}
	}
	return pricingValues
}

func persistOptionsWithTx(tx *gorm.DB, values map[string]string) error {
	if value, ok := values[promptScopePoliciesKey]; ok {
		if err := validatePromptWordlistBindings(tx, value); err != nil {
			return err
		}
	}
	for _, key := range sortedOptionKeys(values) {
		option := Option{Key: key}
		if err := tx.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
			return err
		}
		option.Value = values[key]
		if err := tx.Save(&option).Error; err != nil {
			return err
		}
	}
	return nil
}

func publishPricingOptions(values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	if err := ratio_setting.UpdatePricingOptionsByJSONString(values); err != nil {
		return err
	}
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	for key, value := range values {
		common.OptionMap[key] = value
	}
	common.OptionMapRWMutex.Unlock()
	InvalidatePricingCache()
	return nil
}

func updateOptionMap(key string, value string) (err error) {
	return updateOptionMapWithSource(key, value, false)
}

func updateOptionMapFromDB(key string, value string) error {
	return updateOptionMapWithSource(key, value, true)
}

func updateOptionMapWithSource(key string, value string, fromDB bool) (err error) {
	if key == retiredThemeOptionKey || key == legacyAccessTokenRetireAtKey {
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, key)
		common.OptionMapRWMutex.Unlock()
		return nil
	}
	pricingOptionUpdated := false

	// 检查是否是模型配置 - 使用更规范的方式处理
	handled, err := handleConfigUpdate(key, value, fromDB)
	if err != nil {
		return err
	}
	if handled {
		common.OptionMapRWMutex.Lock()
		common.OptionMap[key] = value
		common.OptionMapRWMutex.Unlock()
		return nil
	}

	// 处理传统配置项...
	if strings.HasSuffix(key, "Permission") {
		intValue, _ := strconv.Atoi(value)
		switch key {
		case "FileUploadPermission":
			common.FileUploadPermission = intValue
		case "FileDownloadPermission":
			common.FileDownloadPermission = intValue
		case "ImageUploadPermission":
			common.ImageUploadPermission = intValue
		case "ImageDownloadPermission":
			common.ImageDownloadPermission = intValue
		}
	}
	if strings.HasSuffix(key, "Enabled") || key == "DefaultCollapseSidebar" || key == "DefaultUseAutoGroup" || key == "SMTPForceAuthLogin" || key == "SMTPInsecureSkipVerify" {
		boolValue := value == "true"
		switch key {
		case "PasswordRegisterEnabled":
			common.PasswordRegisterEnabled = boolValue
		case "PasswordLoginEnabled":
			common.PasswordLoginEnabled = boolValue
		case "EmailVerificationEnabled":
			common.EmailVerificationEnabled = boolValue
		case "GitHubOAuthEnabled":
			common.GitHubOAuthEnabled = boolValue
		case "LinuxDOOAuthEnabled":
			common.LinuxDOOAuthEnabled = boolValue
		case "WeChatAuthEnabled":
			common.WeChatAuthEnabled = boolValue
		case "TelegramOAuthEnabled":
			common.TelegramOAuthEnabled = boolValue
		case "TurnstileCheckEnabled":
			common.TurnstileCheckEnabled = boolValue
		case "RegisterEnabled":
			common.RegisterEnabled = boolValue
		case "EmailDomainRestrictionEnabled":
			common.EmailDomainRestrictionEnabled = boolValue
		case "EmailAliasRestrictionEnabled":
			common.EmailAliasRestrictionEnabled = boolValue
		case "AutomaticDisableChannelEnabled":
			common.AutomaticDisableChannelEnabled = boolValue
		case "AutomaticEnableChannelEnabled":
			common.AutomaticEnableChannelEnabled = boolValue
		case "QuotaRemindEnabled":
			common.QuotaRemindEnabled = boolValue
		case "LogConsumeEnabled":
			common.LogConsumeEnabled = boolValue
		case "DisplayInCurrencyEnabled":
			// 兼容旧字段：同步到新配置 general_setting.quota_display_type（运行时生效）
			// true -> USD, false -> TOKENS
			newVal := "USD"
			if !boolValue {
				newVal = "TOKENS"
			}
			_, _ = config.GlobalConfig.Update("general_setting", map[string]string{"quota_display_type": newVal})
		case "DisplayTokenStatEnabled":
			common.DisplayTokenStatEnabled = boolValue
		case "DrawingEnabled":
			common.DrawingEnabled = boolValue
		case "TaskEnabled":
			common.TaskEnabled = boolValue
		case "TaskPluginEnabled":
			constant.TaskPluginEnabled = boolValue
			jsplugin.DefaultRegistry.SetEnabled(boolValue)
		case "DataExportEnabled":
			common.DataExportEnabled = boolValue
		case "DefaultCollapseSidebar":
			common.DefaultCollapseSidebar = boolValue
		case "MjNotifyEnabled":
			setting.MjNotifyEnabled = boolValue
		case "MjAccountFilterEnabled":
			setting.MjAccountFilterEnabled = boolValue
		case "MjModeClearEnabled":
			setting.MjModeClearEnabled = boolValue
		case "MjForwardUrlEnabled":
			setting.MjForwardUrlEnabled = boolValue
		case "MjActionCheckSuccessEnabled":
			setting.MjActionCheckSuccessEnabled = boolValue
		case "CheckSensitiveEnabled":
			setting.SetCheckSensitiveEnabled(boolValue)
		case "DemoSiteEnabled":
			operation_setting.DemoSiteEnabled = boolValue
		case "SelfUseModeEnabled":
			if operation_setting.SelfUseModeEnabled != boolValue {
				operation_setting.SelfUseModeEnabled = boolValue
				InvalidatePricingCache()
			}
		case "CheckSensitiveOnPromptEnabled":
			setting.SetCheckSensitiveOnPromptEnabled(boolValue)
		case "ModelRequestRateLimitEnabled":
			setting.ModelRequestRateLimitEnabled = boolValue
		case "SMTPSSLEnabled":
			common.SMTPSSLEnabled = boolValue
		case "SMTPStartTLSEnabled":
			common.SMTPStartTLSEnabled = boolValue
		case "SMTPInsecureSkipVerify":
			common.SMTPInsecureSkipVerify = boolValue
		case "SMTPForceAuthLogin":
			common.SMTPForceAuthLogin = boolValue
		case "WorkerAllowHttpImageRequestEnabled":
			system_setting.WorkerAllowHttpImageRequestEnabled = boolValue
		case "DefaultUseAutoGroup":
			setting.DefaultUseAutoGroup = boolValue
		case "ExposeRatioEnabled":
			ratio_setting.SetExposeRatioEnabled(boolValue)
		}
	}
	if key == setting.TaskPluginDisabledFactoryKeysKey {
		jsplugin.DefaultRegistry.SetDisabledFactoryKeys(setting.ParseTaskPluginDisabledFactoryKeys(value))
	}
	switch key {
	case "EmailDomainWhitelist":
		common.EmailDomainWhitelist = strings.Split(value, ",")
	case "SMTPServer":
		common.SMTPServer = value
	case "SMTPPort":
		intValue, _ := strconv.Atoi(value)
		common.SMTPPort = intValue
	case "SMTPAccount":
		common.SMTPAccount = value
	case "SMTPFrom":
		common.SMTPFrom = value
	case "SMTPToken":
		common.SMTPToken = value
	case "ServerAddress":
		system_setting.ServerAddress = value
	case "TaskPublicAddress":
		system_setting.TaskPublicAddress = value
	case "WorkerUrl":
		system_setting.WorkerUrl = value
	case "WorkerValidKey":
		system_setting.WorkerValidKey = value
	case "PayAddress":
		operation_setting.PayAddress = value
	case "Chats":
		err = setting.UpdateChatsByJsonString(value)
	case "AutoGroups":
		err = setting.UpdateAutoGroupsByJsonString(value)
	case "MaxTokenAutoGroups":
		err = setting.UpdateMaxTokenAutoGroups(value)
	case "CustomCallbackAddress":
		operation_setting.CustomCallbackAddress = value
	case "EpayId":
		operation_setting.EpayId = value
	case "EpayKey":
		operation_setting.EpayKey = value
	case "Price":
		parsed, _ := strconv.ParseFloat(value, 64)
		operation_setting.SetPrice(parsed)
	case "USDExchangeRate":
		parsed, _ := strconv.ParseFloat(value, 64)
		operation_setting.SetUSDExchangeRate(parsed)
	case "MinTopUp":
		parsed, _ := strconv.Atoi(value)
		operation_setting.SetMinTopUp(parsed)
	case "StripeApiSecret":
		setting.StripeApiSecret = value
	case "StripeWebhookSecret":
		setting.StripeWebhookSecret = value
	case "StripePriceId":
		setting.StripePriceId = value
	case "StripeUnitPrice":
		setting.StripeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "StripeMinTopUp":
		setting.StripeMinTopUp, _ = strconv.Atoi(value)
	case "StripePromotionCodesEnabled":
		setting.StripePromotionCodesEnabled = value == "true"
	case "CreemApiKey":
		setting.CreemApiKey = value
	case "CreemProducts":
		setting.CreemProducts = value
	case "CreemTestMode":
		setting.CreemTestMode = value == "true"
	case "CreemWebhookSecret":
		setting.CreemWebhookSecret = value
	case "WaffoEnabled":
		setting.WaffoEnabled = value == "true"
	case "WaffoApiKey":
		setting.WaffoApiKey = value
	case "WaffoPrivateKey":
		setting.WaffoPrivateKey = value
	case "WaffoPublicCert":
		setting.WaffoPublicCert = value
	case "WaffoSandboxPublicCert":
		setting.WaffoSandboxPublicCert = value
	case "WaffoSandboxApiKey":
		setting.WaffoSandboxApiKey = value
	case "WaffoSandboxPrivateKey":
		setting.WaffoSandboxPrivateKey = value
	case "WaffoSandbox":
		setting.WaffoSandbox = value == "true"
	case "WaffoMerchantId":
		setting.WaffoMerchantId = value
	case "WaffoNotifyUrl":
		setting.WaffoNotifyUrl = value
	case "WaffoReturnUrl":
		setting.WaffoReturnUrl = value
	case "WaffoSubscriptionReturnUrl":
		setting.WaffoSubscriptionReturnUrl = value
	case "WaffoCurrency":
		setting.WaffoCurrency = value
	case "WaffoUnitPrice":
		setting.WaffoUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoMinTopUp":
		setting.WaffoMinTopUp, _ = strconv.Atoi(value)
	case "WaffoPancakeMerchantID":
		setting.WaffoPancakeMerchantID = value
	case "WaffoPancakePrivateKey":
		setting.WaffoPancakePrivateKey = value
	case "WaffoPancakeReturnURL":
		setting.WaffoPancakeReturnURL = value
	case "WaffoPancakeStoreID":
		setting.WaffoPancakeStoreID = value
	case "WaffoPancakeProductID":
		setting.WaffoPancakeProductID = value
	case "WaffoPancakeUnitPrice":
		setting.WaffoPancakeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoPancakeMinTopUp":
		setting.WaffoPancakeMinTopUp, _ = strconv.Atoi(value)
	case "TopupGroupRatio":
		err = common.UpdateTopupGroupRatioByJSONString(value)
	case "GitHubClientId":
		common.GitHubClientId = value
	case "GitHubClientSecret":
		common.GitHubClientSecret = value
	case "LinuxDOClientId":
		common.LinuxDOClientId = value
	case "LinuxDOClientSecret":
		common.LinuxDOClientSecret = value
	case "LinuxDOMinimumTrustLevel":
		common.LinuxDOMinimumTrustLevel, _ = strconv.Atoi(value)
	case "Footer":
		common.Footer = value
	case "SystemName":
		common.SystemName = value
	case "Logo":
		common.Logo = value
	case "WeChatServerAddress":
		common.WeChatServerAddress = value
	case "WeChatServerToken":
		common.WeChatServerToken = value
	case "WeChatAccountQRCodeImageURL":
		common.WeChatAccountQRCodeImageURL = value
	case "TelegramBotToken":
		common.TelegramBotToken = value
	case "TelegramBotName":
		common.TelegramBotName = value
	case "TurnstileSiteKey":
		common.TurnstileSiteKey = value
	case "TurnstileSecretKey":
		common.TurnstileSecretKey = value
	case "QuotaForNewUser":
		common.QuotaForNewUser, _ = strconv.Atoi(value)
	case "QuotaForInviter":
		common.QuotaForInviter, _ = strconv.Atoi(value)
	case "QuotaForInvitee":
		common.QuotaForInvitee, _ = strconv.Atoi(value)
	case "QuotaRemindThreshold":
		common.QuotaRemindThreshold, _ = strconv.Atoi(value)
	case "PreConsumedQuota":
		common.PreConsumedQuota, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitCount":
		setting.ModelRequestRateLimitCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitDurationMinutes":
		setting.ModelRequestRateLimitDurationMinutes, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitSuccessCount":
		setting.ModelRequestRateLimitSuccessCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitGroup":
		err = setting.UpdateModelRequestRateLimitGroupByJSONString(value)
	case "RetryTimes":
		common.RetryTimes, _ = strconv.Atoi(value)
	case "DataExportInterval":
		common.DataExportInterval, _ = strconv.Atoi(value)
	case "DataExportDefaultTime":
		common.DataExportDefaultTime = value
	case "ModelRatio":
		err = ratio_setting.UpdateModelRatioByJSONString(value)
		pricingOptionUpdated = true
	case "GroupRatio":
		err = ratio_setting.UpdateGroupRatioByJSONString(value)
	case "GroupGroupRatio":
		err = ratio_setting.UpdateGroupGroupRatioByJSONString(value)
	case "UserUsableGroups":
		err = setting.UpdateUserUsableGroupsByJSONString(value)
	case "CompletionRatio":
		err = ratio_setting.UpdateCompletionRatioByJSONString(value)
		pricingOptionUpdated = true
	case "ModelPrice":
		err = ratio_setting.UpdateModelPriceByJSONString(value)
		pricingOptionUpdated = true
	case "CacheRatio":
		err = ratio_setting.UpdateCacheRatioByJSONString(value)
		pricingOptionUpdated = true
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(value)
		pricingOptionUpdated = true
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(value)
		pricingOptionUpdated = true
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(value)
		pricingOptionUpdated = true
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(value)
		pricingOptionUpdated = true
	case "TopUpLink":
		common.TopUpLink = value
	//case "ChatLink":
	//	common.ChatLink = value
	//case "ChatLink2":
	//	common.ChatLink2 = value
	case "ChannelDisableThreshold":
		common.ChannelDisableThreshold, _ = strconv.ParseFloat(value, 64)
	case "QuotaPerUnit":
		var quotaPerUnit float64
		quotaPerUnit, err = strconv.ParseFloat(value, 64)
		if err == nil {
			err = common.SetQuotaPerUnit(quotaPerUnit)
		}
		pricingOptionUpdated = err == nil
	case "SensitiveWords":
		setting.SensitiveWordsFromString(value)
	case "AutomaticDisableKeywords":
		operation_setting.AutomaticDisableKeywordsFromString(value)
	case "AutomaticDisableStatusCodes":
		err = operation_setting.AutomaticDisableStatusCodesFromString(value)
	case "AutomaticRetryStatusCodes":
		err = operation_setting.AutomaticRetryStatusCodesFromString(value)
	case "PayMethods":
		err = operation_setting.UpdatePayMethodsByJsonString(value)
	case "WaffoPayMethods":
		// WaffoPayMethods is read directly from OptionMap via setting.GetWaffoPayMethods().
		// No additional in-memory variable needs to be updated.
	}
	if err != nil {
		return err
	}
	common.OptionMapRWMutex.Lock()
	common.OptionMap[key] = value
	common.OptionMapRWMutex.Unlock()
	if pricingOptionUpdated {
		InvalidatePricingCache()
	}
	return nil
}

func validateLegacyOptionUpdate(key, value string) error {
	if err := validateOptionValue(key, value); err != nil {
		return err
	}
	switch key {
	case "Chats":
		return setting.ValidateChatsJsonString(value)
	case "AutoGroups":
		var candidate []string
		return common.UnmarshalJsonStr(value, &candidate)
	case "TopupGroupRatio":
		var candidate map[string]float64
		return common.UnmarshalJsonStr(value, &candidate)
	case "ModelRequestRateLimitGroup":
		return setting.CheckModelRequestRateLimitGroup(value)
	case "GroupRatio":
		return ratio_setting.CheckGroupRatio(value)
	case "GroupGroupRatio":
		return ratio_setting.CheckGroupGroupRatio(value)
	case "UserUsableGroups":
		var candidate map[string]string
		return common.UnmarshalJsonStr(value, &candidate)
	case "AutomaticDisableStatusCodes", "AutomaticRetryStatusCodes":
		_, err := operation_setting.ParseHTTPStatusCodeRanges(value)
		return err
	case "QuotaPerUnit":
		quotaPerUnit, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return fmt.Errorf("invalid quota per unit: %w", err)
		}
		return common.ValidateQuotaPerUnit(quotaPerUnit)
	case "PayMethods":
		var candidate []map[string]string
		return common.UnmarshalJsonStr(value, &candidate)
	case "HeaderNavModules":
		return setting.ValidateHeaderNavModules(value)
	case "ModelRadarSettings":
		return setting.ValidateModelRadarSettings(value)
	default:
		return nil
	}
}

// handleConfigUpdate 处理分层配置更新，返回是否已处理
func handleConfigUpdate(key, value string, fromDB bool) (bool, error) {
	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return false, nil // 不是分层配置
	}

	configName := parts[0]
	configKey := parts[1]
	configMap := map[string]string{configKey: value}
	var handled bool
	var err error
	if fromDB {
		handled, err = config.GlobalConfig.UpdateFromDB(configName, configMap)
	} else {
		handled, err = config.GlobalConfig.Update(configName, configMap)
	}
	if err != nil || !handled {
		return handled, err
	}
	afterConfigUpdate(configName)
	return true, nil
}

func afterConfigUpdate(configName string) {
	if configName == "billing_setting" {
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	}
}
