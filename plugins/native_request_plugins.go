package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/gin-gonic/gin"
)

// nativeRequestPluginConfig is embedded by host-managed policies that do not
// expose per-instance configuration. Their policy values remain in the
// existing system and channel settings.
type nativeRequestPluginConfig struct{ key string }

func (plugin nativeRequestPluginConfig) ValidateConfig(config json.RawMessage) (json.RawMessage, error) {
	if len(config) == 0 || string(config) == "null" {
		return json.RawMessage("{}"), nil
	}
	var value map[string]any
	if err := common.Unmarshal(config, &value); err != nil || value == nil {
		return nil, fmt.Errorf("config must be a JSON object")
	}
	if len(value) > 0 {
		return nil, fmt.Errorf("plugin %s does not accept instance configuration", plugin.key)
	}
	return json.RawMessage("{}"), nil
}

type protocolPolicyNativePlugin struct{ nativeRequestPluginConfig }

func (protocolPolicyNativePlugin) Candidate(_ context.Context, input jsplugin.NativeCandidateContext) (jsplugin.NativePolicyResult, error) {
	if input.Format == "" {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	channel, _ := input.Channel.(*model.Channel)
	if channel == nil {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	features, _ := input.Features.(channelcompat.RequestFeatureSet)
	plan := channelcompat.PlanForRequest(channel, channelcompat.Protocol(input.Format), input.Model, input.Path, features)
	return jsplugin.NativePolicyResult{Allowed: plan.Status != channelcompat.StatusIncompatible, Code: "protocol_incompatible", Message: plan.Reason}, nil
}

type clientPolicyNativePlugin struct{ nativeRequestPluginConfig }

func (clientPolicyNativePlugin) Candidate(_ context.Context, input jsplugin.NativeCandidateContext) (jsplugin.NativePolicyResult, error) {
	c, _ := input.Host.(*gin.Context)
	if c == nil {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	channel, _ := input.Channel.(*model.Channel)
	client := clientpolicy.Detect(c.Request)
	groupAllowed := clientpolicy.IsGroupAllowed(input.Group, client)
	if channel == nil {
		return jsplugin.NativePolicyResult{Allowed: groupAllowed}, nil
	}
	channelAllowed := clientpolicy.IsChannelAllowed(channel, client)
	if !channelAllowed {
		common.SetContextKey(c, constant.ContextKeyChannelClientBlocked, true)
		allowed := clientpolicy.AllowedClients(channel.GetEffectiveClientPolicy())
		if len(allowed) > 0 {
			seen := common.GetContextKeyStringSlice(c, constant.ContextKeyChannelClientAllowed)
			for _, name := range allowed {
				if !slices.Contains(seen, name) {
					seen = append(seen, name)
				}
			}
			common.SetContextKey(c, constant.ContextKeyChannelClientAllowed, seen)
		}
	}
	return jsplugin.NativePolicyResult{Allowed: groupAllowed && channelAllowed}, nil
}

type distributionRiskNativePlugin struct{ nativeRequestPluginConfig }

func (distributionRiskNativePlugin) Relay(_ context.Context, input jsplugin.NativeRelayContext) (jsplugin.NativePolicyResult, error) {
	c, _ := input.Host.(*gin.Context)
	if c == nil {
		return jsplugin.NativePolicyResult{Allowed: true}, nil
	}
	decision, err := service.CheckDistributionRisk(c, input.UserID, input.TokenID, input.IP, input.UserAgent, input.SessionID)
	if err != nil {
		return jsplugin.NativePolicyResult{Allowed: true}, err
	}
	result := jsplugin.NativePolicyResult{Allowed: decision == nil || !decision.Blocked, Code: "distribution_risk_blocked", Message: "distribution risk policy rejected the request"}
	if decision != nil {
		result.Release = decision.Release
	}
	return result, nil
}

type nativeRequestPluginDefinition struct {
	Key             string
	Name            string
	NameZH          string
	NameZHTW        string
	Description     string
	DescriptionZH   string
	DescriptionZHTW string
	HostHooks       []string
	Handler         jsplugin.NativeRequestPluginHandler
	SettingsTarget  NativeRequestPluginSettingsTarget
	SettingsText    jsplugin.LocalizedText
}

type NativeRequestPluginSettingsTarget string

const (
	NativeRequestSettingsProtocols        NativeRequestPluginSettingsTarget = "protocols"
	NativeRequestSettingsClientPolicy     NativeRequestPluginSettingsTarget = "client-policy"
	NativeRequestSettingsPromptAudit      NativeRequestPluginSettingsTarget = "prompt-audit"
	NativeRequestSettingsPromptWordlists  NativeRequestPluginSettingsTarget = "prompt-wordlists"
	NativeRequestSettingsDistributionRisk NativeRequestPluginSettingsTarget = "distribution-risk"
)

// NativeRequestPluginSettings describes where administrators edit the shared
// settings used by a host-managed request policy. It is served by the host
// management API and is not part of the JavaScript plugin manifest.
type NativeRequestPluginSettings struct {
	Target      NativeRequestPluginSettingsTarget `json:"target"`
	Description jsplugin.LocalizedText            `json:"description"`
}

var nativeRequestPluginDefinitions = []nativeRequestPluginDefinition{
	{
		Key: "protocol-policy", Name: "Protocol policy", NameZH: "协议策略", NameZHTW: "協定策略",
		Description: "Controls where configured protocol conversions are eligible", DescriptionZH: "控制已配置的协议转换适用范围", DescriptionZHTW: "控制已設定的協定轉換適用範圍",
		HostHooks: []string{jsplugin.NativeHookCandidate}, SettingsTarget: NativeRequestSettingsProtocols,
		Handler: protocolPolicyNativePlugin{nativeRequestPluginConfig{key: "protocol-policy"}},
		SettingsText: jsplugin.LocalizedText{
			"en":    "The host always rejects incompatible channels. System and channel settings choose conversion plans; this instance limits where converted plans are eligible.",
			"fr":    "L’hôte écarte toujours les canaux incompatibles. Les réglages système et du canal choisissent les conversions ; cette instance limite les requêtes pouvant les utiliser.",
			"ja":    "互換性のないチャネルは常にホストが除外します。変換方法はシステムとチャネルの設定で選択し、このインスタンスは変換を利用できる範囲を限定します。",
			"ru":    "Хост всегда исключает несовместимые каналы. Преобразования задаются системными настройками и настройками канала, а этот экземпляр ограничивает запросы, которым они доступны.",
			"vi":    "Máy chủ luôn loại các kênh không tương thích. Cách chuyển đổi do cài đặt hệ thống và kênh quyết định; phiên bản này giới hạn yêu cầu được phép dùng các chuyển đổi đó.",
			"zh-CN": "宿主始终会排除不兼容的频道。协议转换方案由系统和频道设置决定；此实例用于限定哪些请求可以使用转换方案。",
			"zh-TW": "主機一律會排除不相容的頻道。協定轉換方案由系統與頻道設定決定；此實例用於限定哪些請求可以使用轉換方案。",
		},
	},
	{
		Key: "client-policy", Name: "Client policy", NameZH: "客户端策略", NameZHTW: "用戶端策略",
		Description: "Applies client identity and channel access policies", DescriptionZH: "应用客户端识别和频道访问策略", DescriptionZHTW: "套用用戶端識別與頻道存取策略",
		HostHooks: []string{jsplugin.NativeHookCandidate}, SettingsTarget: NativeRequestSettingsClientPolicy,
		Handler: clientPolicyNativePlugin{nativeRequestPluginConfig{key: "client-policy"}},
		SettingsText: jsplugin.LocalizedText{
			"en":    "Client matching and access rules stay in shared system and channel settings. This instance controls which requests they apply to.",
			"fr":    "L’identification des clients et les règles d’accès restent dans les réglages système et du canal. Cette instance détermine les requêtes auxquelles elles s’appliquent.",
			"ja":    "クライアントの識別とアクセスルールはシステムとチャネルの共有設定で管理します。このインスタンスは、それらを適用するリクエストの範囲を決めます。",
			"ru":    "Определение клиента и правила доступа остаются в общих системных настройках и настройках канала. Этот экземпляр задаёт запросы, к которым они применяются.",
			"vi":    "Nhận diện ứng dụng khách và quy tắc truy cập vẫn nằm trong cài đặt dùng chung của hệ thống và kênh. Phiên bản này xác định các yêu cầu sẽ áp dụng quy tắc.",
			"zh-CN": "客户端识别和访问规则仍由系统和频道设置统一管理。此实例用于限定这些规则适用的请求范围。",
			"zh-TW": "用戶端識別與存取規則仍由系統與頻道設定統一管理。此實例用於限定這些規則適用的請求範圍。",
		},
	},
	{
		Key: "prompt-audit", Name: "Content moderation", NameZH: "内容审核", NameZHTW: "內容審核",
		Description: "Runs host-managed content moderation for prompts and replies", DescriptionZH: "执行由主机管理的提示词和回复内容审核", DescriptionZHTW: "執行由主機管理的提示詞與回覆內容審核",
		HostHooks: []string{jsplugin.NativeHookPromptInput, jsplugin.NativeHookPromptOutput, jsplugin.NativeHookPromptRecord}, SettingsTarget: NativeRequestSettingsPromptAudit,
		Handler: nativeRequestPluginConfig{key: "prompt-audit"},
		SettingsText: jsplugin.LocalizedText{
			"en":    "Moderation mode, endpoints, groups and retention stay in shared settings. Record-all remains a separate switch; this instance narrows inspection scope.",
			"fr":    "Le mode de modération, les points de terminaison, les groupes et la conservation restent dans les réglages partagés. L’enregistrement de toutes les requêtes a son propre commutateur ; cette instance réduit la portée de l’inspection.",
			"ja":    "モデレーションモード、エンドポイント、グループ、保存期間は共有設定で管理します。全件記録は別のスイッチで、このインスタンスは検査範囲を限定します。",
			"ru":    "Режим модерации, конечные точки, группы и срок хранения остаются в общих настройках. Запись всех запросов переключается отдельно, а этот экземпляр сужает область проверки.",
			"vi":    "Chế độ kiểm duyệt, điểm cuối, nhóm và thời hạn lưu vẫn nằm trong cài đặt dùng chung. Ghi lại tất cả có công tắc riêng; phiên bản này thu hẹp phạm vi kiểm tra.",
			"zh-CN": "内容审核模式、服务端点、分组和保留期限仍由共享设置管理。“记录全部”仍是独立开关；此实例用于进一步限定检查范围。",
			"zh-TW": "內容審核模式、服務端點、群組與保留期限仍由共用設定管理。「全部記錄」仍是獨立開關；此實例用於進一步限定檢查範圍。",
		},
	},
	{
		Key: "prompt-wordlists", Name: "Sensitive words", NameZH: "敏感词", NameZHTW: "敏感詞",
		Description: "Runs host-managed sensitive-word checks", DescriptionZH: "执行由主机管理的敏感词检查", DescriptionZHTW: "執行由主機管理的敏感詞檢查",
		HostHooks: []string{jsplugin.NativeHookPromptInput}, SettingsTarget: NativeRequestSettingsPromptWordlists,
		Handler: nativeRequestPluginConfig{key: "prompt-wordlists"},
		SettingsText: jsplugin.LocalizedText{
			"en":    "Sensitive-word sources and match actions stay in shared settings. The global sensitive-word check must also be on; this instance narrows its scope.",
			"fr":    "Les sources de mots sensibles et leurs actions restent dans les réglages partagés. La vérification globale des mots sensibles doit aussi être activée ; cette instance en réduit la portée.",
			"ja":    "機密語ソースと一致時の処理は共有設定で管理します。全体の機密語チェックも有効にする必要があり、このインスタンスは適用範囲を限定します。",
			"ru":    "Источники чувствительных слов и действия при совпадении остаются в общих настройках. Общую проверку чувствительных слов также нужно включить; этот экземпляр сужает её область.",
			"vi":    "Nguồn từ nhạy cảm và hành động khi khớp vẫn nằm trong cài đặt dùng chung. Cần bật cả kiểm tra từ nhạy cảm toàn cục; phiên bản này thu hẹp phạm vi.",
			"zh-CN": "敏感词来源和命中处理方式仍由共享设置管理。还需开启全局敏感词检查；此实例用于进一步限定适用范围。",
			"zh-TW": "敏感詞來源與命中處理方式仍由共用設定管理。也必須啟用全域敏感詞檢查；此實例用於進一步限定適用範圍。",
		},
	},
	{
		Key: "distribution-risk", Name: "Distribution risk", NameZH: "分发风控", NameZHTW: "分發風控",
		Description: "Runs host-managed request distribution risk checks", DescriptionZH: "执行由主机管理的请求分发风控检查", DescriptionZHTW: "執行由主機管理的請求分發風險檢查",
		HostHooks: []string{jsplugin.NativeHookRelay}, SettingsTarget: NativeRequestSettingsDistributionRisk,
		Handler: distributionRiskNativePlugin{nativeRequestPluginConfig{key: "distribution-risk"}},
		SettingsText: jsplugin.LocalizedText{
			"en":    "Risk must be enabled globally, and its mode still decides shadow or enforcement. Shared settings own thresholds and actions; this instance narrows selected requests checked.",
			"fr":    "Le risque doit être activé globalement et son mode détermine l’observation ou le blocage. Les seuils et actions restent partagés ; cette instance limite les requêtes vérifiées.",
			"ja":    "リスク検出を全体設定で有効にし、監視または適用モードを選びます。しきい値と処理は共有設定で管理し、このインスタンスは検査対象を限定します。",
			"ru":    "Проверку рисков нужно включить глобально; её режим определяет наблюдение или применение. Пороги и действия остаются в общих настройках, а экземпляр ограничивает проверяемые запросы.",
			"vi":    "Cần bật rủi ro toàn cục và chọn chế độ giám sát hoặc thực thi. Ngưỡng và hành động vẫn ở cài đặt dùng chung; phiên bản này thu hẹp các yêu cầu được kiểm tra.",
			"zh-CN": "需先全局启用风控，并由全局模式决定监控或拦截。阈值和处理方式仍由共享设置管理；此实例用于限定哪些已选中的请求会被检查。",
			"zh-TW": "必須先全域啟用風控，並由全域模式決定監控或封鎖。閾值與處理方式仍由共用設定管理；此實例用於限定哪些已選取的請求會接受檢查。",
		},
	},
}

// NativeRequestPluginSettingsFor returns the host settings location and
// ownership description for a built-in policy plugin.
func NativeRequestPluginSettingsFor(key string) (NativeRequestPluginSettings, bool) {
	for _, definition := range nativeRequestPluginDefinitions {
		if definition.Key == key && definition.SettingsTarget != "" {
			description := make(jsplugin.LocalizedText, len(definition.SettingsText))
			for locale, text := range definition.SettingsText {
				description[locale] = text
			}
			return NativeRequestPluginSettings{Target: definition.SettingsTarget, Description: description}, true
		}
	}
	return NativeRequestPluginSettings{}, false
}

// registerNativeRequestPlugins publishes the host adapters as factory plugins.
// They deliberately have no task or provider part and therefore never appear
// as channel providers. Their instances are managed by request_plugin_setting.
func registerNativeRequestPlugins() {
	for _, definition := range nativeRequestPluginDefinitions {
		meta := jsplugin.Meta{
			APIVersion:   jsplugin.APIVersion1,
			Key:          definition.Key,
			Name:         definition.Name,
			NameI18n:     jsplugin.LocalizedText{"zh-CN": definition.NameZH, "zh-TW": definition.NameZHTW},
			Description:  jsplugin.LocalizedText{"en": definition.Description, "zh-CN": definition.DescriptionZH, "zh-TW": definition.DescriptionZHTW},
			Version:      "1.0.0",
			Author:       jsplugin.AuthorMeta{Name: "new-api"},
			Models:       []string{},
			FetchMode:    "",
			AllowedHosts: []string{},
		}
		if _, err := jsplugin.DefaultRegistry.RegisterNativeRequestFactory(meta, definition.HostHooks, definition.Handler); err != nil {
			panic(fmt.Sprintf("register native request plugin %s: %v", definition.Key, err))
		}
	}
}
