package model

import (
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// AdminRevokeUserPlanSubscriptions invalidates every active subscription a user
// holds for the plan, so an administrator can revoke one plan across users
// without targeting individual subscription ids. Cancelling (rather than
// deleting) keeps the billing history intact.
func AdminRevokeUserPlanSubscriptions(userId int, planId int) (int, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?",
		userId, planId, "active", now).Order("id asc").Find(&subs).Error; err != nil {
		return 0, err
	}
	cancelled := 0
	for i := range subs {
		if _, err := AdminInvalidateUserSubscription(subs[i].Id); err != nil {
			return cancelled, err
		}
		cancelled++
	}
	return cancelled, nil
}

// AdminDeleteUserPlanSubscriptions hard-deletes every active subscription a user
// holds for the plan. Unlike cancelling, this removes the records entirely, so it
// is reserved for mistaken or test assignments. Historical expired rows are left
// untouched.
func AdminDeleteUserPlanSubscriptions(userId int, planId int) (int, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?",
		userId, planId, "active", now).Order("id asc").Find(&subs).Error; err != nil {
		return 0, err
	}
	deleted := 0
	for i := range subs {
		if _, err := AdminDeleteUserSubscription(subs[i].Id); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

func resetUserSubscriptionTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64, advanceResetTime bool) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	sub.AmountUsed = 0
	sub.Window5hUsed, sub.Window5hEndTime = 0, 0
	sub.WeeklyUsed, sub.WeeklyEndTime = 0, 0
	if advanceResetTime {
		nextReset := calcNextResetTime(time.Unix(now, 0), plan, sub.EndTime)
		sub.NextResetTime = nextReset
		if nextReset > 0 {
			sub.LastResetTime = now
		} else {
			sub.LastResetTime = 0
		}
	}
	return tx.Save(sub).Error
}

func buildSubscriptionResetResult(plan *SubscriptionPlan, subs []UserSubscription, advanceResetTime bool) *SubscriptionResetResult {
	userIds := make([]int, 0, len(subs))
	seenUsers := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if _, ok := seenUsers[sub.UserId]; ok {
			continue
		}
		seenUsers[sub.UserId] = struct{}{}
		userIds = append(userIds, sub.UserId)
	}
	return &SubscriptionResetResult{
		PlanId:           plan.Id,
		MatchedCount:     len(subs),
		ResetCount:       len(subs),
		UserCount:        len(userIds),
		AdvanceResetTime: advanceResetTime,
		PlanTitle:        plan.Title,
		AffectedUserIds:  userIds,
	}
}

func adminResetUserSubscriptionsByPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND plan_id = ? AND status = ? AND end_time > ?", userId, plan.Id, "active", now).
		Order("end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, common.NewMessage("This user has no active subscription to this plan")
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func adminResetPlanSubscriptionsTx(tx *gorm.DB, plan *SubscriptionPlan, now int64, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if tx == nil || plan == nil {
		return nil, errors.New("invalid reset args")
	}
	var subs []UserSubscription
	if err := lockForUpdate(tx).
		Where("plan_id = ? AND status = ? AND end_time > ?", plan.Id, "active", now).
		Order("user_id asc, end_time asc, id asc").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	for i := range subs {
		if err := resetUserSubscriptionTx(tx, &subs[i], plan, now, advanceResetTime); err != nil {
			return nil, err
		}
	}
	return buildSubscriptionResetResult(plan, subs, advanceResetTime), nil
}

func AdminResetUserSubscriptionsByPlan(userId int, planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if userId <= 0 || planId <= 0 {
		return nil, errors.New("invalid userId or planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetUserSubscriptionsByPlanTx(tx, userId, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func AdminResetPlanSubscriptions(planId int, advanceResetTime bool) (*SubscriptionResetResult, error) {
	if planId <= 0 {
		return nil, errors.New("invalid planId")
	}
	var result *SubscriptionResetResult
	now := GetDBTimestamp()
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		result, err = adminResetPlanSubscriptionsTx(tx, plan, now, advanceResetTime)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	subscriptionIDsByUser := make(map[int][]int, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			subscriptionIDsByUser[sub.UserId] = append(subscriptionIDsByUser[sub.UserId], sub.Id)
		}
	}
	userIDs := make([]int, 0, len(subscriptionIDsByUser))
	for userId := range subscriptionIDsByUser {
		userIDs = append(userIDs, userId)
	}
	slices.Sort(userIDs)
	for _, userId := range userIDs {
		selectedSubscriptionIDs := subscriptionIDsByUser[userId]
		cacheGroup := ""
		policyChanged := false
		userExpiredCount := 0
		var err error
		for attempt := range 3 {
			retryGroupSnapshot := false
			err = DB.Transaction(func(tx *gorm.DB) error {
				var candidates []UserSubscription
				if err := tx.
					Where("user_id = ? AND id IN ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, selectedSubscriptionIDs, "active", now).
					Order("end_time asc, id asc").Find(&candidates).Error; err != nil {
					return err
				}
				candidateByID := make(map[int]UserSubscription, len(candidates))
				groupNames := make([]string, 0, len(candidates)*3)
				for _, candidate := range candidates {
					candidateByID[candidate.Id] = candidate
					groupNames = append(groupNames, candidate.UpgradeGroup, candidate.DowngradeGroup, candidate.PrevUserGroup)
				}
				if _, err := lockGroupNamesIfPresentWithTx(tx, groupNames); err != nil {
					return err
				}
				var user User
				if err := lockForUpdate(tx).Select("id").Where("id = ?", userId).First(&user).Error; err != nil {
					return err
				}
				var due []UserSubscription
				if err := lockForUpdate(tx).
					Where("user_id = ? AND id IN ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, selectedSubscriptionIDs, "active", now).
					Order("end_time asc, id asc").Find(&due).Error; err != nil {
					return err
				}
				for _, sub := range due {
					snapshot, exists := candidateByID[sub.Id]
					if !exists || sub.UpgradeGroup != snapshot.UpgradeGroup || sub.DowngradeGroup != snapshot.DowngradeGroup || sub.PrevUserGroup != snapshot.PrevUserGroup {
						retryGroupSnapshot = true
						return nil
					}
				}
				userExpiredCount = 0
				for i := range due {
					sub := &due[i]
					sub.Status = "expired"
					sub.UpdatedAt = common.GetTimestamp()
					if err := tx.Save(sub).Error; err != nil {
						return err
					}
					userExpiredCount++
					target, changed, err := reconcileSubscriptionGroupMembershipTx(tx, sub, now)
					if err != nil {
						return err
					}
					policyChanged = policyChanged || changed
					if target != "" {
						cacheGroup = target
					}
				}
				return nil
			})
			if retryGroupSnapshot && attempt < 2 {
				continue
			}
			if retryGroupSnapshot && err == nil {
				err = ErrGroupNotFound
			}
			if err != nil || !retryGroupSnapshot || attempt == 2 {
				break
			}
		}
		if err != nil {
			return expiredCount, err
		}
		expiredCount += userExpiredCount
		if cacheGroup != "" || policyChanged {
			refreshSubscriptionUserGroupCache(userId, "subscription expiration")
		}
	}
	return expiredCount, nil
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil || plan == nil {
			continue
		}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := lockForUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old idempotency records to keep table small.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	res := DB.Where("updated_at < ?", cutoff).Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}
