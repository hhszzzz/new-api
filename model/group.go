package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrGroupNotFound                = errors.New("group not found")
	ErrGroupNameExists              = errors.New("group name already exists")
	ErrGroupHasSubscriptions        = errors.New("group is referenced by a subscription plan, active or paused subscription, or unused subscription code")
	ErrGroupRemovalRequiresRegistry = errors.New("groups can only be removed through the group registry")
	ErrGroupNameInvalid             = errors.New("group name is invalid")
	ErrGroupRatioInvalid            = errors.New("group ratio must be non-negative")
	ErrGroupDescriptionTooLong      = errors.New("group description is too long")
)

// Group is the durable registry for user-facing groups. Legacy pricing options
// remain an import/export format while callers migrate to this table.
type Group struct {
	Name        string  `json:"name" gorm:"type:varchar(64);primaryKey"`
	Description string  `json:"description" gorm:"type:varchar(255);not null"`
	Ratio       float64 `json:"ratio" gorm:"not null"`
	SortOrder   int     `json:"sort_order" gorm:"not null"`
	CreatedAt   int64   `json:"created_at" gorm:"bigint;not null"`
	UpdatedAt   int64   `json:"updated_at" gorm:"bigint;not null"`
}

// GroupNameHistory reserves former names for historical display and filters.
// It is never consulted by authorization or routing.
type GroupNameHistory struct {
	OldName   string `json:"old_name" gorm:"type:varchar(64);primaryKey"`
	NewName   string `json:"new_name" gorm:"type:varchar(64);not null"`
	ChangedAt int64  `json:"changed_at" gorm:"bigint;not null"`
}

func validateGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "auto" || utf8.RuneCountInString(name) > 64 || strings.ContainsAny(name, ",\r\n") {
		return "", ErrGroupNameInvalid
	}
	return name, nil
}

func ListGroups() ([]Group, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	var groups []Group
	err := DB.Order("sort_order asc, name asc").Find(&groups).Error
	return groups, err
}

func GetGroupNames() ([]string, error) {
	groups, err := ListGroups()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(groups))
	for _, group := range groups {
		names = append(names, group.Name)
	}
	return names, nil
}

func groupExistsWithTx(tx *gorm.DB, name string) (bool, error) {
	if tx != nil && tx.Migrator().HasTable(&Group{}) {
		var group Group
		if err := tx.Select("name").Where("name = ?", name).First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil
			}
			return false, err
		}
		return group.Name == name, nil
	}
	return ratio_setting.ContainsGroupRatio(name), nil
}

// lockGroupNamesWithTx reserves exact registry rows before user policy rows.
// This keeps assignment writes in the same group -> user -> membership order
// used by registry rename and delete transactions, and avoids MySQL's default
// case-insensitive comparison from authorizing a differently-cased key.
func lockGroupNamesWithTx(tx *gorm.DB, names []string) error {
	missing, err := lockGroupNamesIfPresentWithTx(tx, names)
	if err != nil {
		return err
	}
	if missing {
		return ErrGroupNotFound
	}
	return nil
}

// lockGroupNamesIfPresentWithTx serializes references to any registered group
// while allowing callers that only clean historical references to tolerate
// names removed by an earlier registry change.
func lockGroupNamesIfPresentWithTx(tx *gorm.DB, names []string) (bool, error) {
	names = normalizeOrderedPolicyValues(names)
	if len(names) == 0 || !tx.Migrator().HasTable(&Group{}) {
		return false, nil
	}
	slices.Sort(names)

	var groups []Group
	if err := lockForUpdate(tx).
		Select("name").
		Where("name IN ?", names).
		Order("name asc").
		Find(&groups).Error; err != nil {
		return false, err
	}
	registeredNames := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		registeredNames[group.Name] = struct{}{}
	}
	missing := false
	for _, name := range names {
		if _, exists := registeredNames[name]; !exists {
			missing = true
		}
	}
	return missing, nil
}

// LockRegisteredGroupsWithTx reserves the exact registry rows named by a
// transaction before it writes a group reference. The shared lock order is
// group -> user -> membership, also used by registry rename and deletion.
func LockRegisteredGroupsWithTx(tx *gorm.DB, names ...string) error {
	if tx == nil {
		return errors.New("transaction is not initialized")
	}
	return lockGroupNamesWithTx(tx, names)
}

func groupNamesCovered(lockedNames, referencedNames []string) bool {
	locked := make(map[string]struct{}, len(lockedNames))
	for _, name := range normalizeOrderedPolicyValues(lockedNames) {
		locked[name] = struct{}{}
	}
	for _, name := range normalizeOrderedPolicyValues(referencedNames) {
		if _, exists := locked[name]; !exists {
			return false
		}
	}
	return true
}

func initialUserGroupWithTx(tx *gorm.DB) (string, error) {
	if tx != nil && tx.Migrator().HasTable(&Group{}) {
		var groups []Group
		if err := tx.Order("sort_order asc, name asc").Find(&groups).Error; err != nil {
			return "", err
		}
		if slices.ContainsFunc(groups, func(group Group) bool { return group.Name == defaultUserGroup }) {
			return defaultUserGroup, nil
		}
		if len(groups) == 0 {
			return "", i18n.NewError(i18n.MsgUserPolicyNoGroupsConfigured, nil)
		}
		return groups[0].Name, nil
	}
	if ratio_setting.ContainsGroupRatio(defaultUserGroup) {
		return defaultUserGroup, nil
	}
	groupNames := make([]string, 0)
	for name := range ratio_setting.GetGroupRatioCopy() {
		if name != "" && name != "auto" {
			groupNames = append(groupNames, name)
		}
	}
	slices.Sort(groupNames)
	if len(groupNames) == 0 {
		return "", i18n.NewError(i18n.MsgUserPolicyNoGroupsConfigured, nil)
	}
	return groupNames[0], nil
}

// SyncGroupRegistryFromSettings imports the pre-registry ratio and description
// maps. It is safe to run on every startup and does not remove registered rows.
func SyncGroupRegistryFromSettings() error {
	if DB == nil || !DB.Migrator().HasTable(&Group{}) {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupSettingsWithTx(tx); err != nil {
			return err
		}
		return syncGroupRegistryWithTx(tx)
	})
}

func syncGroupRegistryWithTx(tx *gorm.DB) error {
	ratios, err := readGroupOptionWithTx(tx, "GroupRatio", ratio_setting.GetGroupRatioCopy())
	if err != nil {
		return err
	}
	descriptions, err := readGroupOptionWithTx(tx, "UserUsableGroups", setting.GetUserUsableGroupsCopy())
	if err != nil {
		return err
	}
	names := make([]string, 0, len(ratios))
	for name := range ratios {
		names = append(names, name)
	}
	slices.Sort(names)
	for position, name := range names {
		canonical, err := validateGroupName(name)
		if err != nil || canonical != name {
			return fmt.Errorf("import group %q: %w", name, ErrGroupNameInvalid)
		}
		group := Group{Name: name}
		if err := tx.Where("name = ?", name).First(&group).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err := ensureGroupNameNotHistorical(tx, name); err != nil {
				return err
			}
			now := time.Now().Unix()
			group = Group{Name: name, Description: groupDescription(descriptions[name], name), Ratio: ratios[name], SortOrder: position, CreatedAt: now, UpdatedAt: now}
			if err := tx.Create(&group).Error; err != nil {
				return err
			}
			continue
		}
		if group.Ratio != ratios[name] {
			if err := tx.Model(&Group{}).Where("name = ?", name).Updates(map[string]any{
				"ratio":      ratios[name],
				"updated_at": time.Now().Unix(),
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// All group registry writers lock the same option row before reading the
// shared maps. The insert also reserves the write transaction on SQLite.
func lockGroupSettingsWithTx(tx *gorm.DB) error {
	option := Option{Key: "GroupRatio", Value: ratio_setting.GroupRatio2JSONString()}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&option).Error; err != nil {
		return err
	}
	return lockForUpdate(tx).Where(commonKeyCol+" = ?", option.Key).First(&Option{}).Error
}

func readGroupOptionWithTx[V any](tx *gorm.DB, key string, fallback map[string]V) (map[string]V, error) {
	var option Option
	if err := tx.Where(commonKeyCol+" = ?", key).First(&option).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fallback, nil
		}
		return nil, err
	}
	values := make(map[string]V)
	if err := common.UnmarshalJsonStr(option.Value, &values); err != nil {
		return nil, err
	}
	if values == nil {
		values = make(map[string]V)
	}
	return values, nil
}

func CreateGroup(group Group) error {
	return writeGroup(group, true)
}

func UpdateGroup(group Group) error {
	return writeGroup(group, false)
}

// writeGroup changes one registry entry and keeps the legacy option snapshot in sync.
func writeGroup(group Group, create bool) error {
	name, err := validateGroupName(group.Name)
	if err != nil {
		return err
	}
	if group.Ratio < 0 || math.IsNaN(group.Ratio) || math.IsInf(group.Ratio, 0) {
		return ErrGroupRatioInvalid
	}
	description := strings.TrimSpace(group.Description)
	if utf8.RuneCountInString(description) > 255 {
		return ErrGroupDescriptionTooLong
	}
	if description == "" {
		description = name
	}
	now := time.Now().Unix()
	group.Name = name
	group.Description = description
	group.UpdatedAt = now
	if group.CreatedAt == 0 {
		group.CreatedAt = now
	}
	if err := withGroupRegistryTransaction(func(tx *gorm.DB) error {
		var existing Group
		err := lockForUpdate(tx).Where("name = ?", name).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if !create {
				return ErrGroupNotFound
			}
			if err := ensureGroupNameNotHistorical(tx, name); err != nil {
				return err
			}
			if err := persistGroupSettingsWithTx(tx, "", group.Name, false, &group); err != nil {
				return err
			}
			return tx.Create(&group).Error
		}
		if err != nil {
			return err
		}
		if existing.Name != name {
			if create {
				return ErrGroupNameExists
			}
			return ErrGroupNotFound
		}
		if create {
			return ErrGroupNameExists
		}
		if existing.Ratio != group.Ratio {
			if err := SnapshotUnfinishedTaskGroupRatiosWithTx(tx, name, existing.Ratio); err != nil {
				return err
			}
		}
		if err := persistGroupSettingsWithTx(tx, "", group.Name, false, &group); err != nil {
			return err
		}
		return tx.Model(&Group{}).Where("name = ?", name).Updates(map[string]any{
			"description": description,
			"ratio":       group.Ratio,
			"sort_order":  group.SortOrder,
			"updated_at":  now,
		}).Error
	}); err != nil {
		return err
	}
	loadOptionsFromDatabase()
	BumpSyncTopic(SyncTopicOptions)
	return nil
}

func SnapshotUnfinishedTaskGroupRatiosWithTx(tx *gorm.DB, groupName string, ratio float64) error {
	if tx == nil || !tx.Migrator().HasTable(&Task{}) {
		return nil
	}
	overrides, err := readGroupOptionWithTx(tx, "GroupGroupRatio", ratio_setting.GetGroupRatioSetting().GroupGroupRatio.ReadAll())
	if err != nil {
		return err
	}
	const batchSize = 250
	var tasks []Task
	// Lock task rows while adding the ratio snapshot. Task status updates lock
	// the same rows and preserve this snapshot when their in-memory Task value
	// was loaded before the group-setting transaction.
	return lockForUpdate(tx).Model(&Task{}).
		Select("id, user_id, private_data").
		Where(commonGroupCol+" = ? AND status NOT IN ?", groupName, []TaskStatus{TaskStatusSuccess, TaskStatusFailure}).
		FindInBatches(&tasks, batchSize, func(batchTx *gorm.DB, _ int) error {
			userIDs := make([]int, 0, len(tasks))
			seenUserIDs := make(map[int]struct{}, len(tasks))
			for i := range tasks {
				if _, exists := seenUserIDs[tasks[i].UserId]; exists {
					continue
				}
				seenUserIDs[tasks[i].UserId] = struct{}{}
				userIDs = append(userIDs, tasks[i].UserId)
			}
			userGroups := make(map[int]string, len(userIDs))
			if len(userIDs) > 0 {
				var users []User
				if err := batchTx.Select("id, "+commonGroupCol).Where("id IN ?", userIDs).Find(&users).Error; err != nil {
					return err
				}
				for i := range users {
					userGroups[users[i].Id] = users[i].Group
				}
			}
			for i := range tasks {
				task := &tasks[i]
				billing := task.PrivateData.BillingContext
				if billing != nil && (billing.GroupRatioSnapshot || billing.GroupRatio > 0) {
					continue
				}
				groupRatio := ratio
				if specialRatio, ok := overrides[userGroups[task.UserId]][groupName]; ok {
					groupRatio = specialRatio
				}
				if billing == nil {
					billing = &TaskBillingContext{}
					task.PrivateData.BillingContext = billing
				}
				billing.GroupRatio = groupRatio
				billing.GroupRatioSnapshot = true
				if err := batchTx.Model(&Task{}).Where("id = ?", task.ID).Update("private_data", task.PrivateData).Error; err != nil {
					return err
				}
			}
			return nil
		}).Error
}

func SnapshotChangedTaskGroupRatiosWithTx(tx *gorm.DB, values map[string]string) error {
	rawRatios, changesRatios := values["GroupRatio"]
	rawOverrides, changesOverrides := values["GroupGroupRatio"]
	if !changesRatios && !changesOverrides {
		return nil
	}
	ratios, err := readGroupOptionWithTx(tx, "GroupRatio", ratio_setting.GetGroupRatioCopy())
	if err != nil {
		return err
	}
	changedGroups := make(map[string]struct{})
	if changesRatios {
		var updated map[string]float64
		if err := common.UnmarshalJsonStr(rawRatios, &updated); err != nil {
			return err
		}
		for name, currentRatio := range ratios {
			updatedRatio, exists := updated[name]
			if !exists || updatedRatio != currentRatio {
				changedGroups[name] = struct{}{}
			}
		}
	}
	if changesOverrides {
		var updated map[string]map[string]float64
		if err := common.UnmarshalJsonStr(rawOverrides, &updated); err != nil {
			return err
		}
		current, err := readGroupOptionWithTx(tx, "GroupGroupRatio", ratio_setting.GetGroupRatioSetting().GroupGroupRatio.ReadAll())
		if err != nil {
			return err
		}
		for primary, groups := range current {
			for group, currentRatio := range groups {
				updatedRatio, exists := updated[primary][group]
				if !exists || updatedRatio != currentRatio {
					changedGroups[group] = struct{}{}
				}
			}
		}
		for primary, groups := range updated {
			for group, updatedRatio := range groups {
				currentRatio, exists := current[primary][group]
				if !exists || updatedRatio != currentRatio {
					changedGroups[group] = struct{}{}
				}
			}
		}
	}
	for group := range changedGroups {
		ratio, exists := ratios[group]
		if !exists {
			ratio = 1
		}
		if err := SnapshotUnfinishedTaskGroupRatiosWithTx(tx, group, ratio); err != nil {
			return err
		}
	}
	return nil
}

func withGroupRegistryTransaction(update func(tx *gorm.DB) error) error {
	optionUpdateMu.Lock()
	defer optionUpdateMu.Unlock()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupSettingsWithTx(tx); err != nil {
			return err
		}
		return update(tx)
	})
}

// RenameGroup applies a registry rename and the live database references in a
// single primary-database transaction. Historical logs and audit archives keep
// their original group strings.
func RenameGroup(oldName string, updated Group) error {
	oldName = strings.TrimSpace(oldName)
	newName, err := validateGroupName(updated.Name)
	if err != nil {
		return err
	}
	updated.Name = newName
	if oldName == "" || oldName == "auto" {
		return ErrGroupNameInvalid
	}
	if newName == oldName {
		return UpdateGroup(updated)
	}
	if updated.Ratio < 0 || math.IsNaN(updated.Ratio) || math.IsInf(updated.Ratio, 0) {
		return ErrGroupRatioInvalid
	}
	updated.Description = strings.TrimSpace(updated.Description)
	if utf8.RuneCountInString(updated.Description) > 255 {
		return ErrGroupDescriptionTooLong
	}
	users := make([]int, 0)
	policyVersions := make(map[int]int64)
	if err := withGroupRegistryTransaction(func(tx *gorm.DB) error {
		var group Group
		if err := lockForUpdate(tx).Where("name = ?", oldName).First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrGroupNotFound
			}
			return err
		}
		if group.Name != oldName {
			return ErrGroupNotFound
		}
		var collision Group
		if err := tx.Where("name = ?", newName).First(&collision).Error; err == nil {
			return ErrGroupNameExists
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := ensureGroupNameNotHistorical(tx, newName); err != nil {
			return err
		}
		if err := SnapshotUnfinishedTaskGroupRatiosWithTx(tx, oldName, group.Ratio); err != nil {
			return err
		}
		if err := tx.Model(&UserGroupMembership{}).Where("group_name = ?", oldName).Distinct("user_id").Pluck("user_id", &users).Error; err != nil {
			return err
		}
		var legacyUsers []int
		if err := tx.Model(&User{}).Where(commonGroupCol+" = ? OR topup_group = ?", oldName, oldName).Distinct("id").Pluck("id", &legacyUsers).Error; err != nil {
			return err
		}
		users = uniqueInts(append(users, legacyUsers...))
		if err := lockGroupPolicyUsersWithTx(tx, users); err != nil {
			return err
		}
		if err := renameGroupReferencesWithTx(tx, oldName, newName, &users); err != nil {
			return err
		}
		users = uniqueInts(users)
		if err := persistGroupSettingsWithTx(tx, oldName, newName, false, &updated); err != nil {
			return err
		}
		for _, userId := range users {
			version, err := IncrementUserPolicyVersionWithTx(tx, userId)
			if err != nil {
				return err
			}
			policyVersions[userId] = version
		}
		if err := tx.Create(&GroupNameHistory{OldName: oldName, NewName: newName, ChangedAt: time.Now().Unix()}).Error; err != nil {
			return err
		}
		return tx.Model(&Group{}).Where("name = ?", oldName).Updates(map[string]any{
			"name":        newName,
			"description": groupDescription(updated.Description, newName),
			"ratio":       updated.Ratio,
			"sort_order":  updated.SortOrder,
			"updated_at":  time.Now().Unix(),
		}).Error
	}); err != nil {
		return err
	}
	finishGroupReferenceUpdates(users, policyVersions)
	loadOptionsFromDatabase()
	InitChannelCache()
	if err := PurgeSubscriptionPlanCache(); err != nil {
		common.SysError(common.LogText("failed to purge subscription plan cache: %v", err))
	}
	BumpSyncTopic(SyncTopicOptions)
	BumpSyncTopic(SyncTopicChannels)
	BumpSyncTopic(SyncTopicSubscriptionPlans)
	return nil
}

func groupDescription(description, name string) string {
	description = strings.TrimSpace(description)
	if description == "" {
		return name
	}
	return description
}

func DeleteGroup(name string) error {
	name = strings.TrimSpace(name)
	if _, err := validateGroupName(name); err != nil {
		return err
	}
	users := make([]int, 0)
	policyVersions := make(map[int]int64)
	if err := withGroupRegistryTransaction(func(tx *gorm.DB) error {
		var group Group
		if err := lockForUpdate(tx).Where("name = ?", name).First(&group).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrGroupNotFound
			}
			return err
		}
		if group.Name != name {
			return ErrGroupNotFound
		}
		if err := ensureGroupHasNoPlanOrActiveSubscription(tx, name); err != nil {
			return err
		}
		if err := SnapshotUnfinishedTaskGroupRatiosWithTx(tx, name, group.Ratio); err != nil {
			return err
		}
		if err := tx.Model(&UserGroupMembership{}).Where("group_name = ?", name).Distinct("user_id").Pluck("user_id", &users).Error; err != nil {
			return err
		}
		var legacyUsers []int
		if err := tx.Model(&User{}).Where(commonGroupCol+" = ? OR topup_group = ?", name, name).Distinct("id").Pluck("id", &legacyUsers).Error; err != nil {
			return err
		}
		users = uniqueInts(append(users, legacyUsers...))
		if err := lockGroupPolicyUsersWithTx(tx, users); err != nil {
			return err
		}
		if err := deleteGroupReferencesWithTx(tx, name, &users); err != nil {
			return err
		}
		users = uniqueInts(users)
		if err := persistGroupSettingsWithTx(tx, name, "", true, nil); err != nil {
			return err
		}
		for _, userId := range users {
			version, err := IncrementUserPolicyVersionWithTx(tx, userId)
			if err != nil {
				return err
			}
			policyVersions[userId] = version
		}
		if err := tx.Create(&GroupNameHistory{OldName: name, NewName: "", ChangedAt: time.Now().Unix()}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&Group{}, "name = ?", name).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	finishGroupReferenceUpdates(users, policyVersions)
	loadOptionsFromDatabase()
	InitChannelCache()
	BumpSyncTopic(SyncTopicOptions)
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

func ensureGroupHasNoPlanOrActiveSubscription(tx *gorm.DB, groupName string) error {
	var plans int64
	if err := tx.Model(&SubscriptionPlan{}).Where("upgrade_group = ? OR downgrade_group = ?", groupName, groupName).Count(&plans).Error; err != nil {
		return err
	}
	if plans > 0 {
		return ErrGroupHasSubscriptions
	}
	var subscriptions int64
	if err := tx.Model(&UserSubscription{}).Where("status = ? AND (upgrade_group = ? OR downgrade_group = ? OR prev_user_group = ?)", SubscriptionStatusActive, groupName, groupName, groupName).Count(&subscriptions).Error; err != nil {
		return err
	}
	if subscriptions > 0 {
		return ErrGroupHasSubscriptions
	}
	var pausedSubscriptions int64
	if err := tx.Model(&UserSubscription{}).Where("status = ? AND (upgrade_group = ? OR downgrade_group = ? OR prev_user_group = ?)", SubscriptionStatusPaused, groupName, groupName, groupName).Count(&pausedSubscriptions).Error; err != nil {
		return err
	}
	if pausedSubscriptions > 0 {
		return ErrGroupHasSubscriptions
	}
	hasSnapshotReference, err := groupHasUnconsumedSubscriptionRedemptionSnapshotReference(tx, groupName)
	if err != nil {
		return err
	}
	if hasSnapshotReference {
		return ErrGroupHasSubscriptions
	}
	return nil
}

func GroupHistoryNames() ([]GroupNameHistory, error) {
	var history []GroupNameHistory
	err := DB.Order("changed_at desc, old_name asc").Find(&history).Error
	return history, err
}

func groupListContains(groups []string, name string) bool {
	return slices.Contains(groups, name)
}
