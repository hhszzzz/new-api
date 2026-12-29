package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		if int64(plan.DurationValue) > math.MaxInt32 {
			return 0, errors.New("duration_value is too large")
		}
		end := start.AddDate(plan.DurationValue, 0, 0)
		if end.Unix() <= start.Unix() {
			return 0, errors.New("subscription end time overflow")
		}
		return end.Unix(), nil
	case SubscriptionDurationMonth:
		if int64(plan.DurationValue) > math.MaxInt32 {
			return 0, errors.New("duration_value is too large")
		}
		end := start.AddDate(0, plan.DurationValue, 0)
		if end.Unix() <= start.Unix() {
			return 0, errors.New("subscription end time overflow")
		}
		return end.Unix(), nil
	case SubscriptionDurationDay:
		if int64(plan.DurationValue) > (math.MaxInt64/int64(time.Second))/(24*60*60) {
			return 0, errors.New("duration_value is too large")
		}
		seconds := int64(plan.DurationValue) * 24 * 60 * 60
		return start.Add(time.Duration(seconds) * time.Second).Unix(), nil
	case SubscriptionDurationHour:
		if int64(plan.DurationValue) > (math.MaxInt64/int64(time.Second))/(60*60) {
			return 0, errors.New("duration_value is too large")
		}
		seconds := int64(plan.DurationValue) * 60 * 60
		return start.Add(time.Duration(seconds) * time.Second).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		if plan.CustomSeconds > math.MaxInt64/int64(time.Second) {
			return 0, errors.New("custom_seconds is too large")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		if plan.QuotaResetCustomSeconds > math.MaxInt64/int64(time.Second) {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	Status             string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt          int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt          int64  `json:"updated_at" gorm:"bigint;index"`
}

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			return tx.Save(sub).Error
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	return tx.Save(sub).Error
}

// rollUsageWindows opens a fresh window for every limited rolling window whose
// previous window has closed (or never opened). Unlimited windows are ignored.
func (s *UserSubscription) rollUsageWindows(now int64) {
	if s.Window5hAmount > 0 && s.Window5hEndTime <= now {
		s.Window5hUsed, s.Window5hEndTime = 0, now+SubscriptionWindow5hSeconds
	}
	if s.WeeklyAmount > 0 && s.WeeklyEndTime <= now {
		s.WeeklyUsed, s.WeeklyEndTime = 0, now+SubscriptionWindowWeeklySeconds
	}
}

// exhaustedUsageWindow returns a user-facing reason when a rolling window
// cannot absorb amount, or "" when every window still has room. Callers must
// roll the windows first so a closed window is not reported as exhausted.
func (s *UserSubscription) exhaustedUsageWindow(amount int64) string {
	format := func(label string, end int64) string {
		return fmt.Sprintf("%s额度已用完，将于 %s 重置", label, time.Unix(end, 0).Format("2006-01-02 15:04:05"))
	}
	if s.Window5hAmount > 0 && s.Window5hAmount-s.Window5hUsed < amount {
		return format("5 小时", s.Window5hEndTime)
	}
	if s.WeeklyAmount > 0 && s.WeeklyAmount-s.WeeklyUsed < amount {
		return format("每周", s.WeeklyEndTime)
	}
	return ""
}

// addUsageWindowDelta applies a consume (positive) or refund (negative) delta
// to every limited window. Window counters saturate instead of failing so a
// settlement can never be rejected by a secondary limit.
func (s *UserSubscription) addUsageWindowDelta(delta int64) {
	apply := func(used int64) int64 {
		if delta > 0 && used > math.MaxInt64-delta {
			return math.MaxInt64
		}
		return max(used+delta, 0)
	}
	if s.Window5hAmount > 0 {
		s.Window5hUsed = apply(s.Window5hUsed)
	}
	if s.WeeklyAmount > 0 {
		s.WeeklyUsed = apply(s.WeeklyUsed)
	}
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
// When group is non-empty, only subscriptions that granted that group may fund the
// request, so a request in a subscription-owned group never draws on an unrelated
// subscription.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64, group string) (*SubscriptionPreConsumeResult, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return nil, errors.New("requestId is empty")
	}
	if amount <= 0 {
		return nil, errors.New("amount must be > 0")
	}
	now := GetDBTimestamp()

	returnValue := &SubscriptionPreConsumeResult{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing SubscriptionPreConsumeRecord
		query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
		if query.Error != nil {
			return query.Error
		}
		if query.RowsAffected > 0 {
			if existing.Status == "refunded" {
				return errors.New("subscription pre-consume already refunded")
			}
			var sub UserSubscription
			if err := tx.Where("id = ?", existing.UserSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = existing.PreConsumed
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = sub.AmountUsed
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}

		var subs []UserSubscription
		if err := lockForUpdate(tx).
			Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
			Order("end_time asc, id asc").
			Find(&subs).Error; err != nil {
			return errors.New("no active subscription")
		}
		if len(subs) == 0 {
			return errors.New("no active subscription")
		}
		blockedReason := ""
		for _, candidate := range subs {
			sub := candidate
			subGroup := strings.TrimSpace(sub.UpgradeGroup)
			// 非通用订阅（upgrade_group 非空）只能为其授予的分组付费；无分组的通用
			// 订阅仍可为任意分组付费，保持历史行为。
			if group != "" && subGroup != group && subGroup != "" {
				continue
			}
			plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
			if err != nil {
				return err
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
				return err
			}
			usedBefore := sub.AmountUsed
			if sub.AmountTotal > 0 && sub.AmountTotal-usedBefore < amount {
				blockedReason = "总额度不足"
				continue
			}
			sub.rollUsageWindows(now)
			if reason := sub.exhaustedUsageWindow(amount); reason != "" {
				blockedReason = reason
				continue
			}
			record := &SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: sub.Id,
				PreConsumed:        amount,
				Status:             "consumed",
			}
			if err := tx.Create(record).Error; err != nil {
				var dup SubscriptionPreConsumeRecord
				if err2 := tx.Where("request_id = ?", requestId).First(&dup).Error; err2 == nil {
					if dup.Status == "refunded" {
						return errors.New("subscription pre-consume already refunded")
					}
					returnValue.UserSubscriptionId = sub.Id
					returnValue.PreConsumed = dup.PreConsumed
					returnValue.AmountTotal = sub.AmountTotal
					returnValue.AmountUsedBefore = sub.AmountUsed
					returnValue.AmountUsedAfter = sub.AmountUsed
					return nil
				}
				return err
			}
			if amount > math.MaxInt64-sub.AmountUsed {
				return errors.New("subscription used amount overflow")
			}
			sub.AmountUsed += amount
			sub.addUsageWindowDelta(amount)
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = amount
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = usedBefore
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}
		if blockedReason != "" {
			return fmt.Errorf("subscription quota insufficient, need=%d: %s", amount, blockedReason)
		}
		return fmt.Errorf("subscription quota insufficient, need=%d", amount)
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).
			Where("request_id = ?", requestId).First(&record).Error; err != nil {
			return err
		}
		if record.Status == "refunded" {
			return nil
		}
		if record.PreConsumed > 0 {
			if record.UserSubscriptionId <= 0 {
				return errors.New("invalid userSubscriptionId")
			}
			if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
				return err
			}
		}
		record.Status = "refunded"
		return tx.Save(&record).Error
	})
}

// Update subscription used amount by delta (positive consume more, negative refund).
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta)
	})
}

// SettleUserSubscriptionDelta applies a post-request settlement delta and
// returns the amount actually applied to AmountUsed. Unlike
// PostConsumeUserSubscriptionDelta, which refuses overruns during reservation,
// a positive delta that exceeds the remaining allowance fills the subscription
// to AmountTotal and logs the uncovered part so subsequent requests do not keep
// passing small pre-consumes on an unexhausted plan.
func SettleUserSubscriptionDelta(userSubscriptionId int, delta int64) (applied int64, err error) {
	return SettleSubscriptionQuota(userSubscriptionId, delta, nil)
}

// SettleSubscriptionQuota applies the subscription charge and token adjustment
// through the shared settlement transaction. Usage-window counters follow the
// amount actually applied to the subscription's total quota.
func SettleSubscriptionQuota(userSubscriptionId int, delta int64, token *SettlementToken) (applied int64, err error) {
	if userSubscriptionId <= 0 {
		return 0, errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return 0, nil
	}
	err = settleQuota(delta, token, 0, func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		charge := delta
		if charge > 0 {
			if sub.AmountUsed < 0 {
				sub.AmountUsed = 0
			}
			if sub.AmountTotal > 0 {
				charge = min(charge, max(sub.AmountTotal-max(sub.AmountUsed, 0), int64(0)))
			} else {
				charge = min(charge, math.MaxInt64-sub.AmountUsed)
			}
		} else if charge < 0 {
			if charge == math.MinInt64 || sub.AmountUsed <= 0 {
				charge = 0
			} else if -charge > sub.AmountUsed {
				charge = -sub.AmountUsed
			}
		}
		newUsed := max(sub.AmountUsed+charge, 0)
		applied = newUsed - sub.AmountUsed
		sub.AmountUsed = newUsed
		sub.addUsageWindowDelta(applied)
		return tx.Save(&sub).Error
	})
	if err != nil {
		return 0, err
	}
	if delta > 0 && applied < delta {
		common.SysLog(common.LogText("subscription %d exhausted at settlement, %d quota of the final delta uncovered", userSubscriptionId, delta-applied))
	}
	return applied, nil
}

func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	if tx == nil || userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	if delta > 0 && sub.AmountUsed > math.MaxInt64-delta {
		return errors.New("subscription used amount overflow")
	}
	if delta < 0 && delta != math.MinInt64 && sub.AmountUsed < -delta {
		sub.AmountUsed = 0
	} else if delta == math.MinInt64 {
		sub.AmountUsed = 0
	} else {
		sub.AmountUsed += delta
		if sub.AmountUsed < 0 {
			sub.AmountUsed = 0
		}
	}
	if sub.AmountTotal > 0 && sub.AmountUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", sub.AmountUsed, sub.AmountTotal)
	}
	sub.addUsageWindowDelta(delta)
	return tx.Save(&sub).Error
}
