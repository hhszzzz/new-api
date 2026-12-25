package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var user User
	if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
		return "", err
	}
	return strings.TrimSpace(user.Group), nil
}

func addSubscriptionGroupMembershipTx(tx *gorm.DB, userId int, group string) (bool, bool, error) {
	group = strings.TrimSpace(group)
	if tx == nil || userId <= 0 || group == "" {
		return false, false, nil
	}
	var memberships []UserGroupMembership
	if err := lockForUpdate(tx).
		Where("user_id = ?", userId).
		Order("sort_order asc, id asc").
		Find(&memberships).Error; err != nil {
		if policyTableMissing(err) {
			return false, false, nil
		}
		return false, true, err
	}

	// A migrated installation can have the policy table before its existing
	// users have been backfilled. Materialize the old primary group first so
	// assigning a subscription never silently discards that authorization.
	membershipChanged := false
	if len(memberships) == 0 {
		legacyGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return false, true, err
		}
		legacyGroups := legacyUserGroups(legacyGroup)
		manual := true
		legacyMembership := UserGroupMembership{
			UserId:    userId,
			GroupName: legacyGroups[0],
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&legacyMembership).Error; err != nil {
			return false, true, err
		}
		memberships = append(memberships, legacyMembership)
		membershipChanged = true
	}

	for _, existing := range memberships {
		if existing.GroupName == group {
			// 手动分配与订阅授予互斥：该分组已由管理员手动分配时，不允许再绑定订阅，
			// 否则“订阅独占计费”与“手动分组可用余额”两条规则会同时命中同一用户。
			if existing.Manual != nil && *existing.Manual {
				return false, true, fmt.Errorf("分组 %s 已由管理员手动分配，无法绑定订阅；请先移除该分组后再绑定", group)
			}
			return membershipChanged, true, nil
		}
	}
	manual := false
	sortOrder := memberships[len(memberships)-1].SortOrder + 1
	membership := UserGroupMembership{UserId: userId, GroupName: group, SortOrder: sortOrder, Manual: &manual}
	if err := tx.Create(&membership).Error; err != nil {
		return false, true, err
	}
	return true, true, nil
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	// Nothing to do if neither an explicit downgrade target nor an upgrade snapshot exists.
	if downgradeGroup == "" && upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	// If another active upgraded subscription exists, keep the current group.
	var activeSub UserSubscription
	activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group = ?",
		sub.UserId, "active", now, sub.Id, upgradeGroup).
		Order("end_time desc, id desc").
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
		return "", nil
	}
	// Determine the downgrade target: an explicit downgrade group takes precedence,
	// otherwise revert to the group held before purchase (legacy behavior).
	target := downgradeGroup
	if target == "" {
		// Legacy behavior: only revert when the subscription actually elevated the user.
		if currentGroup != upgradeGroup {
			return "", nil
		}
		target = strings.TrimSpace(sub.PrevUserGroup)
	}
	if target == "" || target == currentGroup {
		return "", nil
	}
	if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
		Update("group", target).Error; err != nil {
		return "", err
	}
	return target, nil
}

// applySubscriptionDowngradeMembershipTx makes an explicit downgrade group
// the user's primary, durable membership after the subscription grant ends.
// Existing manual memberships are preserved; a subscription-only target is
// promoted to manual so a later unrelated subscription cannot remove it.
func applySubscriptionDowngradeMembershipTx(tx *gorm.DB, userId int, group string) (bool, error) {
	group = strings.TrimSpace(group)
	if tx == nil || userId <= 0 || group == "" {
		return false, errors.New("invalid subscription downgrade membership")
	}

	changed := false
	var memberships []UserGroupMembership
	if err := lockForUpdate(tx).
		Where("user_id = ?", userId).
		Order("sort_order asc, id asc").
		Find(&memberships).Error; err != nil {
		return false, err
	}
	if len(memberships) == 0 {
		legacyGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return false, err
		}
		legacyGroups := legacyUserGroups(legacyGroup)
		manual := true
		membership := UserGroupMembership{
			UserId:    userId,
			GroupName: legacyGroups[0],
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&membership).Error; err != nil {
			return false, err
		}
		memberships = append(memberships, membership)
		changed = true
	}

	targetFound := false
	for i := range memberships {
		if memberships[i].GroupName != group {
			continue
		}
		targetFound = true
		if memberships[i].Manual != nil && !*memberships[i].Manual {
			if err := tx.Model(&UserGroupMembership{}).Where("id = ?", memberships[i].Id).
				Update("manual", true).Error; err != nil {
				return false, err
			}
			changed = true
		}
		break
	}
	if !targetFound {
		manual := true
		membership := UserGroupMembership{
			UserId:    userId,
			GroupName: group,
			SortOrder: 0,
			Manual:    &manual,
		}
		if err := tx.Create(&membership).Error; err != nil {
			return false, err
		}
		memberships = append(memberships, membership)
		changed = true
	}

	nextOrder := 1
	for i := range memberships {
		desiredOrder := nextOrder
		if memberships[i].GroupName == group {
			desiredOrder = 0
		} else {
			nextOrder++
		}
		if memberships[i].SortOrder == desiredOrder {
			continue
		}
		if err := tx.Model(&UserGroupMembership{}).Where("id = ?", memberships[i].Id).
			Update("sort_order", desiredOrder).Error; err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func reconcileSubscriptionGroupMembershipTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, bool, error) {
	if tx == nil || sub == nil {
		return "", false, errors.New("invalid subscription group reconcile args")
	}
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	downgradeGroup := strings.TrimSpace(sub.DowngradeGroup)
	if upgradeGroup == "" && downgradeGroup == "" {
		return "", false, nil
	}
	// Match policy edits and subscription grants: lock the user before any
	// membership rows so all account-policy mutations use one lock order.
	if _, err := getUserGroupByIdTx(tx, sub.UserId); err != nil {
		return "", false, err
	}
	var membershipProbe UserGroupMembership
	if err := tx.Where("user_id = ?", sub.UserId).Limit(1).Find(&membershipProbe).Error; err != nil {
		if policyTableMissing(err) {
			target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return target, false, legacyErr
		}
		return "", false, err
	}

	policyChanged := false
	applyDowngrade := upgradeGroup == ""
	if upgradeGroup != "" {
		var activeGrantCount int64
		err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group = ?",
				sub.UserId, "active", now, sub.Id, upgradeGroup).
			Count(&activeGrantCount).Error
		if policyTableMissing(err) {
			target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return target, false, legacyErr
		}
		if err != nil {
			return "", false, err
		}
		if activeGrantCount == 0 {
			applyDowngrade = true
			var membership UserGroupMembership
			err := lockForUpdate(tx).
				Where("user_id = ? AND group_name = ?", sub.UserId, upgradeGroup).
				First(&membership).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				if policyTableMissing(err) {
					target, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
					return target, false, legacyErr
				}
				return "", false, err
			}
			if err == nil && membership.Manual != nil && !*membership.Manual {
				if err := tx.Delete(&membership).Error; err != nil {
					return "", false, err
				}
				policyChanged = true
			}
		}
	}
	if downgradeGroup != "" && applyDowngrade {
		changed, err := applySubscriptionDowngradeMembershipTx(tx, sub.UserId, downgradeGroup)
		if err != nil {
			return "", false, err
		}
		policyChanged = policyChanged || changed
	}

	// Expiration releases only the membership held by this subscription. Manual
	// memberships remain untouched. An explicit DowngradeGroup becomes the new
	// primary membership; otherwise membership order naturally preserves the
	// pre-subscription primary group. PrevUserGroup remains the fallback for old
	// databases without policy tables (handled above).
	target, primaryChanged, err := syncUserPrimaryGroupWithTx(tx, sub.UserId)
	if err != nil {
		if policyTableMissing(err) {
			legacyTarget, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return legacyTarget, false, legacyErr
		}
		return "", false, err
	}
	_, topupChanged, err := syncUserTopupGroupWithTx(tx, sub.UserId)
	if err != nil {
		if policyTableMissing(err) {
			legacyTarget, legacyErr := downgradeUserGroupForSubscriptionTx(tx, sub, now)
			return legacyTarget, false, legacyErr
		}
		return "", false, err
	}
	policyChanged = policyChanged || primaryChanged || topupChanged
	if policyChanged {
		if _, err := IncrementUserPolicyVersionWithTx(tx, sub.UserId); err != nil {
			return "", false, err
		}
	}
	if !primaryChanged {
		// The membership may have changed while the primary group stayed the
		// same. Callers use a non-empty target only for user-facing primary-group
		// messages and cache-group refreshes, so do not report a false transition.
		target = ""
	}
	return target, policyChanged, nil
}

func refreshSubscriptionUserGroupCache(userId int, operation string) {
	if err := PublishUserPolicyCache(userId); err != nil {
		common.SysError(fmt.Sprintf("failed to refresh user group cache after %s for user %d: %v", operation, userId, err))
	}
}

// HasActiveSubscriptionGrantingGroup reports whether the user holds an active
// subscription that granted the given group. A request routed through such a
// group must be funded by that subscription alone: wallet balance can never pay
// for it, even after the subscription quota is exhausted.
func HasActiveSubscriptionGrantingGroup(userId int, group string) (bool, error) {
	granted, _, err := GetActiveSubscriptionGroupGrant(userId, group)
	return granted, err
}

// GetActiveSubscriptionGroupGrant reports whether an active subscription grants
// the group and, if so, whether wallet balance may take over once every granting
// subscription's quota is exhausted. A single granting subscription that forbids
// wallet overflow blocks the fallback for the whole group.
func GetActiveSubscriptionGroupGrant(userId int, group string) (granted bool, allowWalletOverflow bool, err error) {
	group = strings.TrimSpace(group)
	if userId <= 0 || group == "" {
		return false, false, nil
	}
	now := common.GetTimestamp()
	var overflowFlags []bool
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group = ?",
			userId, "active", now, group).
		Pluck("allow_wallet_overflow", &overflowFlags).Error; err != nil {
		return false, false, err
	}
	if len(overflowFlags) == 0 {
		return false, false, nil
	}
	return true, !slices.Contains(overflowFlags, false), nil
}

// EnsureNoActiveSubscriptionsForGroups rejects removing the given groups while an
// active subscription still grants them. Group configuration lives in settings
// rather than a table, so without this guard an administrator could delete a group
// that a live subscription is funding, leaving the user with a granted group that no
// longer routes. Cancelling the subscription first releases the group.
func EnsureNoActiveSubscriptionsForGroups(groups []string) error {
	return ensureNoActiveSubscriptionsForGroupsWithTx(DB, groups)
}

func ensureNoActiveSubscriptionsForGroupsWithTx(tx *gorm.DB, groups []string) error {
	if len(groups) == 0 {
		return nil
	}
	normalized := normalizePolicyValues(groups)
	if len(normalized) == 0 {
		return nil
	}
	if !tx.Migrator().HasTable(&UserSubscription{}) {
		return nil
	}
	now := getDBTimestamp(tx)
	var used []string
	err := tx.Model(&UserSubscription{}).
		Distinct("upgrade_group").
		Where("status = ? AND end_time > ? AND upgrade_group IN ?", "active", now, normalized).
		Pluck("upgrade_group", &used).Error
	if err != nil {
		if policyTableMissing(err) {
			return nil
		}
		return err
	}
	if len(used) == 0 {
		return nil
	}
	slices.Sort(used)
	return fmt.Errorf("分组 %s 仍被活跃订阅使用，无法删除；请先取消相关订阅", strings.Join(used, ", "))
}

// HasActiveSubscriptionForGroup reports whether the user holds an active subscription
// that may fund a request in the given group: either it grants that group, or it is a
// generic subscription without a target group (legacy quota packs that never changed a
// user's group). Group-tied subscriptions may only fund the group they granted, which
// keeps subscription quota from being drained by traffic in other groups.
func HasActiveSubscriptionForGroup(userId int, group string) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	query := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now)
	if group = strings.TrimSpace(group); group != "" {
		query = query.Where("upgrade_group = ? OR upgrade_group = ''", group)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// UserActiveSubscriptionsAllowWalletOverflow returns whether wallet balance may be used
// after the user's subscription quota is exhausted. A single active subscription that
// disallows wallet overflow (allow_wallet_overflow = false) blocks the fallback.
func UserActiveSubscriptionsAllowWalletOverflow(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var strictCount int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ? AND allow_wallet_overflow = ?",
			userId, "active", now, false).
		Count(&strictCount).Error; err != nil {
		return false, err
	}
	return strictCount == 0, nil
}

type subscriptionGroupMutationSnapshot struct {
	UserId         int
	Status         string
	UpgradeGroup   string
	DowngradeGroup string
	PrevUserGroup  string
}

func withLockedSubscriptionGroupMutation(userSubscriptionId int, update func(tx *gorm.DB, sub *UserSubscription) error) error {
	const maxRetries = 3
	for attempt := range maxRetries {
		var snapshot subscriptionGroupMutationSnapshot
		if err := DB.Model(&UserSubscription{}).
			Select("user_id", "status", "upgrade_group", "downgrade_group", "prev_user_group").
			Where("id = ?", userSubscriptionId).
			Take(&snapshot).Error; err != nil {
			return err
		}

		retrySnapshot := false
		err := DB.Transaction(func(tx *gorm.DB) error {
			groupNames := []string{snapshot.UpgradeGroup, snapshot.DowngradeGroup, snapshot.PrevUserGroup}
			missingGroups, err := lockGroupNamesIfPresentWithTx(tx, groupNames)
			if err != nil {
				return err
			}
			if missingGroups && (snapshot.Status == SubscriptionStatusActive || snapshot.Status == SubscriptionStatusPaused) {
				retrySnapshot = true
				return ErrGroupNotFound
			}
			var user User
			if err := lockForUpdate(tx).Select("id").Where("id = ?", snapshot.UserId).First(&user).Error; err != nil {
				return err
			}
			var sub UserSubscription
			if err := lockForUpdate(tx).Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			if sub.UserId != snapshot.UserId || sub.Status != snapshot.Status || sub.UpgradeGroup != snapshot.UpgradeGroup ||
				sub.DowngradeGroup != snapshot.DowngradeGroup || sub.PrevUserGroup != snapshot.PrevUserGroup {
				retrySnapshot = true
				return nil
			}
			return update(tx, &sub)
		})
		if errors.Is(err, ErrGroupNotFound) && retrySnapshot {
			continue
		}
		if err != nil {
			return err
		}
		if !retrySnapshot {
			return nil
		}
		if attempt == maxRetries-1 {
			return ErrGroupNotFound
		}
	}
	return ErrGroupNotFound
}
