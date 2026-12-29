package request_plugin_setting

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/match"
	"github.com/QuantumNous/new-api/setting/config"
)

// InstancesOption is the option key of the instance list.
const InstancesOption = "request_plugin_setting.instances"
const LegacyMigrationOption = "request_plugin_setting.native_migrated"
const DefaultMigrationOption = "request_plugin_setting.defaults_migrated"

// Instance is one configured use of a request plugin. Global instances run
// on every request, group instances on the requests of their groups, and a
// channel runs the instances its request_plugins setting lists. Models
// narrows any of them by exact client model name or re: expression. An
// empty list accepts every model. Failure handling follows meta.optional;
// the required member of older saved lists is dropped on load.
//
// A plugin scope instance runs where its plugin's meta.scope says instead,
// on every channel and model that fits it, new ones included, but only where
// the scope an administrator confirmed holds the request too: a plugin
// update that narrows its scope applies at once, and one that widens it
// reaches the new requests once an administrator confirms it again.
type Instance struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Plugin  string          `json:"plugin"`
	Enabled bool            `json:"enabled"`
	Global  bool            `json:"global"`
	Groups  []string        `json:"groups"`
	Models  []string        `json:"models"`
	Config  json.RawMessage `json:"config"`
	// Derived on config load. Reading it on every request would scan the
	// whole keyword list just to decide whether to buffer a reply.
	BuiltinReplyOff bool `json:"-"`
	// Only this exact plugin source may read inline Base64 in this instance.
	MediaReadHash string `json:"media_read_hash,omitempty"`
	// PluginScope is the confirmed scope of a plugin scope instance; nil for
	// an instance placed by hand.
	PluginScope *Scope `json:"plugin_scope,omitempty"`
}

// Scope holds the model rules and channel types an administrator confirmed.
// An empty list leaves that side open.
type Scope struct {
	Models       []string `json:"models"`
	ChannelTypes []int    `json:"channel_types"`
	// Written by the host when a confirmation includes regexes. Older
	// confirmations granted only literal names, even those starting in re:.
	ModelRuleVersion int `json:"model_rule_version,omitempty"`
}

// Instances is the stored instance list. Runtime readers use an immutable
// snapshot published after the config manager commits a complete update.
type Instances []Instance

// Snapshot is the complete request-plugin config generation. Runtime callers
// hold one immutable value for an entire request so instance and migration
// state cannot change underneath it.
type Snapshot struct {
	Instances      Instances
	NativeMigrated []string
}

var configSnapshot atomic.Pointer[Snapshot]

func (list *Instances) UnmarshalJSON(data []byte) error {
	var decoded []Instance
	if err := common.Unmarshal(data, &decoded); err != nil {
		return err
	}
	for index := range decoded {
		// Only these built-ins pass every reply unless explicitly enabled.
		// Leave unrecognized configurations to the plugin.
		switch decoded[index].Plugin {
		case "content-moderation", "request-filter", "request-redact":
			raw := decoded[index].Config
			var fields map[string]json.RawMessage
			if len(raw) == 0 || (common.Unmarshal(raw, &fields) == nil && fields != nil) {
				flag, present := fields["replies"]
				decoded[index].BuiltinReplyOff = !present || string(flag) == "false"
			}
		}
		// Lists saved before models existed read as every model.
		if decoded[index].Models == nil {
			decoded[index].Models = []string{}
		}
		// Import old approvals as exact rules. A declaration with the same
		// text now describes a different scope and needs the usual review.
		scope := decoded[index].PluginScope
		if scope == nil || scope.ModelRuleVersion != 0 {
			continue
		}
		for i, name := range scope.Models {
			if rule := match.LiteralModelRule(name); rule != name {
				scope.Models[i] = rule
				scope.ModelRuleVersion = 1
			}
		}
	}
	*list = decoded
	return nil
}

type RequestPluginSetting struct {
	Instances      Instances `json:"instances"`
	NativeMigrated []string  `json:"native_migrated"`
}

var requestPluginSetting = RequestPluginSetting{Instances: Instances{}}

func init() {
	config.GlobalConfig.Register("request_plugin_setting", &requestPluginSetting)
	requestPluginSetting.PublishConfig()
}

// PublishConfig publishes a detached instance list after the config manager
// has validated and applied it. Readers never race with its reflective update.
func (s *RequestPluginSetting) PublishConfig() {
	instances := slices.Clone(s.Instances)
	for index := range instances {
		instances[index].Groups = slices.Clone(instances[index].Groups)
		instances[index].Models = slices.Clone(instances[index].Models)
		instances[index].Config = slices.Clone(instances[index].Config)
		if instances[index].PluginScope != nil {
			instances[index].PluginScope = instances[index].PluginScope.Clone()
		}
	}
	if instances == nil {
		instances = Instances{}
	}
	migratedPlugins := slices.Clone(s.NativeMigrated)
	if migratedPlugins == nil {
		migratedPlugins = []string{}
	}
	configSnapshot.Store(&Snapshot{Instances: instances, NativeMigrated: migratedPlugins})
}

// GetSnapshot returns the immutable config generation currently serving new
// requests. Callers must not mutate it.
func GetSnapshot() *Snapshot {
	if snapshot := configSnapshot.Load(); snapshot != nil {
		return snapshot
	}
	return &Snapshot{Instances: Instances{}, NativeMigrated: []string{}}
}

// GetInstances returns the immutable instance list in option order. Callers
// must not modify it.
func GetInstances() []Instance {
	return GetSnapshot().Instances
}

// IsPluginEnabled reports whether at least one enabled instance names key. It
// is used by host-owned compatibility paths while those paths are being
// migrated behind their native request-plugin adapters.
func IsPluginEnabled(key string) bool {
	for _, instance := range GetInstances() {
		if instance.Enabled && instance.Plugin == key {
			return true
		}
	}
	return false
}

func HasPluginInstance(key string) bool {
	return GetSnapshot().HasPluginInstance(key)
}

func (snapshot *Snapshot) HasPluginInstance(key string) bool {
	if snapshot == nil {
		return false
	}
	for _, instance := range snapshot.Instances {
		if instance.Plugin == key {
			return true
		}
	}
	return false
}

// GetMigratedPluginKeys returns the host plugins whose legacy settings were
// adopted by the request-plugin lifecycle.
func GetMigratedPluginKeys() []string {
	return slices.Clone(GetSnapshot().NativeMigrated)
}

// IsPluginManaged reports whether the plugin has ever been adopted by the
// request-plugin lifecycle. Migration markers keep a removed legacy adapter
// from falling back to its old always-on entry point after an administrator
// deletes the migrated instance.
func IsPluginManaged(key string) bool {
	return GetSnapshot().IsPluginManaged(key)
}

func (snapshot *Snapshot) IsPluginManaged(key string) bool {
	if snapshot == nil {
		return false
	}
	if snapshot.HasPluginInstance(key) {
		return true
	}
	return slices.Contains(snapshot.NativeMigrated, key)
}

// Applies reports whether an enabled instance of key covers this request.
// The order does not matter here because this method answers only whether any
// matching instance exists. Execution order remains the stored list order.
func Applies(key, group, model string, channelType int, bound []string) bool {
	return GetSnapshot().Applies(key, group, model, channelType, bound)
}

func (snapshot *Snapshot) Applies(key, group, model string, channelType int, bound []string) bool {
	if snapshot == nil {
		return false
	}
	base, _, hasModifier := strings.Cut(model, "@")
	if !hasModifier {
		base = model
	}
	for _, instance := range snapshot.Instances {
		if !instance.Enabled || instance.Plugin != key {
			continue
		}
		if instance.PluginScope != nil {
			if instance.PluginScope.Covers(model, base, channelType) {
				return true
			}
			continue
		}
		if len(instance.Models) > 0 && !slices.Contains(instance.Models, model) && !slices.Contains(instance.Models, base) {
			continue
		}
		if instance.Global || group != "" && slices.Contains(instance.Groups, group) || slices.Contains(bound, instance.ID) {
			return true
		}
	}
	return false
}

// LegacyBuiltInInstances is the one-time migration payload for host policies
// that now run through the request-plugin registry. It is intentionally
// explicit and stable so a restart never creates duplicate instances.
func LegacyBuiltInInstances() []Instance {
	return []Instance{
		{ID: "native_protocol_policy", Name: "Protocol policy", Plugin: "protocol-policy", Enabled: true, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
		{ID: "native_client_policy", Name: "Client policy", Plugin: "client-policy", Enabled: true, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
		{ID: "native_prompt_audit", Name: "Content moderation", Plugin: "prompt-audit", Enabled: true, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
		{ID: "native_prompt_wordlists", Name: "Sensitive words", Plugin: "prompt-wordlists", Enabled: true, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
		{ID: "native_distribution_risk", Name: "Distribution risk", Plugin: "distribution-risk", Enabled: true, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
	}
}

// DefaultRequestPluginInstances are installed JavaScript request policies that
// should be visible in the request-processing workspace on first migration.
// They start disabled so adding an instance does not silently change request
// behavior or attempt to call an unconfigured external service.
func DefaultRequestPluginInstances() []Instance {
	return []Instance{
		{ID: "default_auto_reasoning", Name: "Automatic reasoning", Plugin: "auto-reasoning", Enabled: false, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
		{ID: "default_param_override", Name: "Global parameter override", Plugin: "param-override", Enabled: false, Global: true, Groups: []string{}, Models: []string{}, Config: json.RawMessage("{}")},
	}
}

// IsLegacyBuiltInPlugin identifies the request plugin adapters whose old host
// entry points must honor an instance's lifecycle.
func IsLegacyBuiltInPlugin(key string) bool {
	switch key {
	case "protocol-policy", "client-policy", "prompt-audit", "prompt-wordlists", "distribution-risk":
		return true
	default:
		return false
	}
}

// Both manual filters and plugin scopes check the full client name and
// its base without trailing modifiers.
func matchesClientModel(rules []string, model, base string) bool {
	return len(rules) == 0 || match.ModelRule.Any(model, rules) || base != model && match.ModelRule.Any(base, rules)
}

// MatchesModel applies the administrator's filter to a manually placed instance.
func (i *Instance) MatchesModel(model, base string) bool {
	return matchesClientModel(i.Models, model, base)
}

// Covers reports whether the scope holds a request for model, whose name
// without its @ modifiers is base, sent through a channel of channelType; 0
// before a channel is selected, when only a scope without channel types
// holds it.
func (s *Scope) Covers(model, base string, channelType int) bool {
	if !matchesClientModel(s.Models, model, base) {
		return false
	}
	return len(s.ChannelTypes) == 0 || channelType > 0 && slices.Contains(s.ChannelTypes, channelType)
}

// Equal reports whether the scope holds the same models and channel types,
// in any order.
func (s *Scope) Equal(models []string, channelTypes []int) bool {
	return sameItems(s.Models, models) && sameItems(s.ChannelTypes, channelTypes)
}

func sameItems[T cmp.Ordered](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	if slices.Equal(a, b) {
		return true
	}
	// Compare the rules themselves, including multiplicity, without
	// changing the order shown to the administrator.
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Clone normalizes the confirmation for storage. The version is derived
// from the confirmed strings, independent of any client-supplied value.
func (s *Scope) Clone() *Scope {
	confirmed := &Scope{Models: append([]string{}, s.Models...), ChannelTypes: append([]int{}, s.ChannelTypes...)}
	if slices.ContainsFunc(s.Models, match.IsModelRegex) {
		confirmed.ModelRuleVersion = 1
	}
	return confirmed
}
