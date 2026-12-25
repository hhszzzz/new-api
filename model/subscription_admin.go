package model

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"gorm.io/gorm"
)

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (*common.Message, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return nil, err
	}
	if !plan.Enabled {
		return nil, i18n.NewError(i18n.MsgSubscriptionPlanDisabled, nil)
	}
	sourceNote = strings.TrimSpace(sourceNote)
	if utf8.RuneCountInString(sourceNote) > 255 {
		return nil, errors.New("source_note is too long")
	}
	groupChanged := false
	policyChanged := false
	var groupMessage *common.Message
	err = DB.Transaction(func(tx *gorm.DB) error {
		// Match normal subscription purchases: serialize the user row before
		// checking purchase limits or changing memberships.
		if err := lockGroupNamesWithTx(tx, []string{plan.UpgradeGroup, plan.DowngradeGroup}); err != nil {
			return err
		}
		var userRow User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&userRow).Error; err != nil {
			return err
		}
		beforeGroups, err := getUserGroupsWithTx(tx, userId)
		if err != nil {
			return err
		}
		subscription, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin")
		if err != nil {
			return err
		}
		if sourceNote != "" {
			if err := tx.Model(&UserSubscription{}).Where("id = ?", subscription.Id).
				Update("source_note", sourceNote).Error; err != nil {
				return err
			}
		}
		policyChanged = subscription.PolicyChanged
		afterGroups, err := getUserGroupsWithTx(tx, userId)
		if err != nil {
			return err
		}
		if slices.Equal(beforeGroups, afterGroups) {
			return nil
		}
		groupChanged = true
		beforePrimary, afterPrimary := "", ""
		if len(beforeGroups) > 0 {
			beforePrimary = beforeGroups[0]
		}
		if len(afterGroups) > 0 {
			afterPrimary = afterGroups[0]
		}
		if afterPrimary != beforePrimary && afterPrimary != "" {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": afterPrimary})
			return nil
		}
		upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
		if upgradeGroup != "" && !slices.Contains(beforeGroups, upgradeGroup) && slices.Contains(afterGroups, upgradeGroup) {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": upgradeGroup})
			return nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if groupChanged || policyChanged {
		refreshSubscriptionUserGroupCache(userId, "admin subscription creation")
	}
	return groupMessage, nil
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     "cancelled",
			"end_time":   now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription update")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}

// AdminPauseUserSubscription suspends an active subscription: it stops funding
// requests and releases the group it granted, but keeps its quota and can be
// resumed later. The remaining validity is preserved across the pause.
func AdminPauseUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := GetDBTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if sub.Status != SubscriptionStatusActive || sub.EndTime <= now {
			return ErrSubscriptionNotActive
		}
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     SubscriptionStatusPaused,
			"paused_at":  now,
			"updated_at": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription pause")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}

// AdminResumeUserSubscription reactivates a paused subscription, extends its
// end time by the paused duration and re-grants its group.
func AdminResumeUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := GetDBTimestamp()
	policyChanged := false
	var groupMessage *common.Message
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		if sub.Status != SubscriptionStatusPaused {
			return ErrSubscriptionNotPaused
		}
		pausedFor := int64(0)
		if sub.PausedAt > 0 && now > sub.PausedAt {
			pausedFor = now - sub.PausedAt
		}
		endTime := sub.EndTime
		if endTime > 0 && endTime <= math.MaxInt64-pausedFor {
			endTime += pausedFor
		}
		if endTime <= now {
			return i18n.NewError(i18n.MsgSubscriptionExpiredCannotResume, nil)
		}
		if err := tx.Model(sub).Updates(map[string]any{
			"status":     SubscriptionStatusActive,
			"paused_at":  0,
			"end_time":   endTime,
			"updated_at": common.GetTimestamp(),
		}).Error; err != nil {
			return err
		}
		upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
		if upgradeGroup == "" {
			return nil
		}
		membershipChanged, policyTablesAvailable, err := addSubscriptionGroupMembershipTx(tx, sub.UserId, upgradeGroup)
		if err != nil {
			return err
		}
		if !policyTablesAvailable {
			return tx.Model(&User{}).Where("id = ?", sub.UserId).Update("group", upgradeGroup).Error
		}
		target, primaryChanged, err := syncUserPrimaryGroupWithTx(tx, sub.UserId)
		if err != nil {
			return err
		}
		policyChanged = membershipChanged || primaryChanged
		if policyChanged {
			if _, err := IncrementUserPolicyVersionWithTx(tx, sub.UserId); err != nil {
				return err
			}
		}
		if primaryChanged && target != "" {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": target})
		} else if membershipChanged {
			groupMessage = common.NewMessage("User group will be upgraded to {{group}}", map[string]any{"group": upgradeGroup})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if policyChanged && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription resume")
	}
	return groupMessage, nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (*common.Message, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	policyChanged := false
	var userId int
	err := withLockedSubscriptionGroupMutation(userSubscriptionId, func(tx *gorm.DB, sub *UserSubscription) error {
		userId = sub.UserId
		target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
		if err != nil {
			return err
		}
		policyChanged = changed
		if target != "" {
			cacheGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if (cacheGroup != "" || policyChanged) && userId > 0 {
		refreshSubscriptionUserGroupCache(userId, "admin subscription deletion")
	}
	if cacheGroup != "" {
		return common.NewMessage("User group will be reverted to {{group}}", map[string]any{"group": cacheGroup}), nil
	}
	return nil, nil
}
