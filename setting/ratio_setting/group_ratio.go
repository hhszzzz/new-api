package ratio_setting

import (
	"errors"
	"math"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/types"
)

var defaultGroupRatio = map[string]float64{
	"default": 1,
	"vip":     1,
	"svip":    1,
}

var groupRatioMap = types.NewRWMap[string, float64]()

var defaultGroupGroupRatio = map[string]map[string]float64{
	"vip": {
		"edit_this": 0.9,
	},
}

var groupGroupRatioMap = types.NewRWMap[string, map[string]float64]()

var defaultGroupSpecialUsableGroup = map[string]map[string]string{}

type GroupRatioSetting struct {
	GroupRatio              *types.RWMap[string, float64]            `json:"group_ratio"`
	GroupGroupRatio         *types.RWMap[string, map[string]float64] `json:"group_group_ratio"`
	GroupSpecialUsableGroup *types.RWMap[string, map[string]string]  `json:"group_special_usable_group"`
}

var groupRatioSetting GroupRatioSetting
var groupRatioSettingSnapshot atomic.Pointer[GroupRatioSetting]

func init() {
	groupSpecialUsableGroup := types.NewRWMap[string, map[string]string]()
	groupSpecialUsableGroup.AddAll(defaultGroupSpecialUsableGroup)

	groupRatioMap.AddAll(defaultGroupRatio)
	groupGroupRatioMap.AddAll(defaultGroupGroupRatio)

	groupRatioSetting = GroupRatioSetting{
		GroupSpecialUsableGroup: groupSpecialUsableGroup,
		GroupRatio:              groupRatioMap,
		GroupGroupRatio:         groupGroupRatioMap,
	}

	config.GlobalConfig.Register("group_ratio_setting", &groupRatioSetting)
	groupRatioSetting.PublishConfig()
}

func GetGroupRatioSetting() *GroupRatioSetting {
	return groupRatioSettingSnapshot.Load()
}

func (setting *GroupRatioSetting) PublishConfig() {
	if setting.GroupRatio == nil {
		setting.GroupRatio = types.NewRWMap[string, float64]()
	}
	if setting.GroupGroupRatio == nil {
		setting.GroupGroupRatio = types.NewRWMap[string, map[string]float64]()
	}
	if setting.GroupSpecialUsableGroup == nil {
		setting.GroupSpecialUsableGroup = types.NewRWMap[string, map[string]string]()
	}

	snapshot := *setting
	groupRatioSettingSnapshot.Store(&snapshot)
}

func GetGroupRatioCopy() map[string]float64 {
	return GetGroupRatioSetting().GroupRatio.ReadAll()
}

func GetGroupSpecialUsableGroupCopy() map[string]map[string]string {
	configured := GetGroupRatioSetting().GroupSpecialUsableGroup.ReadAll()
	copyRules := make(map[string]map[string]string, len(configured))
	for primary, rules := range configured {
		copyRules[primary] = make(map[string]string, len(rules))
		for target, description := range rules {
			copyRules[primary][target] = description
		}
	}
	return copyRules
}

func ContainsGroupRatio(name string) bool {
	_, ok := GetGroupRatioSetting().GroupRatio.Get(name)
	return ok
}

func GroupRatio2JSONString() string {
	return GetGroupRatioSetting().GroupRatio.MarshalJSONString()
}

func UpdateGroupRatioByJSONString(jsonStr string) error {
	handled, err := config.GlobalConfig.Update("group_ratio_setting", map[string]string{
		"group_ratio": jsonStr,
	})
	if !handled {
		return errors.New("group ratio setting is not registered")
	}
	return err
}

func GetGroupRatio(name string) float64 {
	ratio, ok := GetGroupRatioSetting().GroupRatio.Get(name)
	if !ok {
		common.SysLog(common.LogText("group ratio not found: %s", name))
		return 1
	}
	return ratio
}

func GetGroupGroupRatio(userGroup, usingGroup string) (float64, bool) {
	gp, ok := GetGroupRatioSetting().GroupGroupRatio.Get(userGroup)
	if !ok {
		return -1, false
	}
	ratio, ok := gp[usingGroup]
	if !ok {
		return -1, false
	}
	return ratio, true
}

func GroupGroupRatio2JSONString() string {
	return GetGroupRatioSetting().GroupGroupRatio.MarshalJSONString()
}

func UpdateGroupGroupRatioByJSONString(jsonStr string) error {
	handled, err := config.GlobalConfig.Update("group_ratio_setting", map[string]string{
		"group_group_ratio": jsonStr,
	})
	if !handled {
		return errors.New("group ratio setting is not registered")
	}
	return err
}

func CheckGroupRatio(jsonStr string) error {
	checkGroupRatio := make(map[string]float64)
	err := common.UnmarshalJsonStr(jsonStr, &checkGroupRatio)
	if err != nil {
		return err
	}
	for name, ratio := range checkGroupRatio {
		if ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			return errors.New("group ratio must be not less than 0: " + name)
		}
	}
	return nil
}

func CheckGroupGroupRatio(jsonStr string) error {
	checkGroupGroupRatio := make(map[string]map[string]float64)
	if err := common.UnmarshalJsonStr(jsonStr, &checkGroupGroupRatio); err != nil {
		return err
	}
	for primaryGroup, overrides := range checkGroupGroupRatio {
		for group, ratio := range overrides {
			if ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return errors.New("group ratio must be not less than 0: " + primaryGroup + " -> " + group)
			}
		}
	}
	return nil
}
