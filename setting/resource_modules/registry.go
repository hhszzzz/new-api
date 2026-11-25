package resource_modules

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

// AccessSnapshot describes a user's evaluated access to one sidebar resource module.
type AccessSnapshot struct {
	Enabled      bool            `json:"enabled"`
	Capabilities map[string]bool `json:"capabilities,omitempty"`
}

// ModuleSpec declares a sidebar Resources module evaluated per user.
type ModuleSpec struct {
	Key        string
	SidebarKey string
	Order      int
	Evaluate   func(role int, userGroups []string) AccessSnapshot
}

var (
	registryMu sync.RWMutex
	registry   = map[string]ModuleSpec{}
)

// Register adds or replaces a sidebar resource module specification.
func Register(spec ModuleSpec) {
	key := strings.TrimSpace(spec.Key)
	if key == "" || spec.Evaluate == nil {
		return
	}
	spec.Key = key
	spec.SidebarKey = strings.TrimSpace(spec.SidebarKey)
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[key] = spec
}

// List returns all registered resource modules ordered by Order then Key.
func List() []ModuleSpec {
	registryMu.RLock()
	specs := make([]ModuleSpec, 0, len(registry))
	for _, spec := range registry {
		specs = append(specs, spec)
	}
	registryMu.RUnlock()

	slices.SortFunc(specs, func(a, b ModuleSpec) int {
		if a.Order != b.Order {
			if a.Order < b.Order {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Key, b.Key)
	})
	return specs
}

// EvaluateAll computes access snapshots for every registered resource module.
func EvaluateAll(role int, userGroups []string) map[string]AccessSnapshot {
	specs := List()
	result := make(map[string]AccessSnapshot, len(specs))
	for _, spec := range specs {
		snap := spec.Evaluate(role, userGroups)
		if len(snap.Capabilities) > 0 {
			copied := make(map[string]bool, len(snap.Capabilities))
			maps.Copy(copied, snap.Capabilities)
			snap.Capabilities = copied
		}
		result[spec.Key] = snap
	}
	return result
}

// DefaultSidebarConfig returns the default resources sidebar section map.
func DefaultSidebarConfig() map[string]any {
	specs := List()
	section := map[string]any{
		"enabled": true,
	}
	for _, spec := range specs {
		if spec.SidebarKey != "" {
			section[spec.SidebarKey] = true
		}
	}
	return section
}
