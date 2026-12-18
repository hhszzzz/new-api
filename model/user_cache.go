package model

import (
	"errors"
	"fmt"
	"math"

	hostdto "github.com/QuantumNous/new-api/dto"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

const userCacheSchemaVersion = 9

type UserBase struct {
	Id                      int      `json:"id"`
	Group                   string   `json:"group"`
	Groups                  []string `json:"groups"`
	TopupGroup              string   `json:"topup_group"`
	ModelLimitsEnabled      bool     `json:"model_limits_enabled"`
	ModelLimits             []string `json:"model_limits"`
	ModelBlocklistEnabled   bool     `json:"model_blocklist_enabled"`
	ModelBlocklist          []string `json:"model_blocklist"`
	RpmLimit                *int     `json:"-"`
	ConcurrencyLimit        *int     `json:"-"`
	StreamTpsLimit          *int     `json:"-"`
	FirstTokenDelayMs       *int     `json:"-"`
	PolicyVersion           int64    `json:"-"`
	Email                   string   `json:"email"`
	Quota                   int      `json:"quota"`
	Status                  int      `json:"status"`
	Role                    int      `json:"role"`
	Username                string   `json:"username"`
	Setting                 string   `json:"setting"`
	AuthVersion             int64    `json:"-"`
	CacheSchema             int      `json:"-"`
	CacheExpiresAt          int64    `json:"-"`
	CacheMAC                string   `json:"-"`
	RateLimitBonusExpiresAt int64    `json:"-"`
}

func (user UserBase) cacheMAC() (string, error) {
	user.Quota = 0
	return authCacheMAC(getUserCacheKey(user.Id), struct {
		User                    UserBase
		AuthVersion             int64
		PolicyVersion           int64
		RpmLimit                *int
		ConcurrencyLimit        *int
		StreamTpsLimit          *int
		FirstTokenDelayMs       *int
		RateLimitBonusExpiresAt int64
		CacheSchema             int
		CacheExpiresAt          int64
	}{
		User:                    user,
		AuthVersion:             user.AuthVersion,
		PolicyVersion:           user.PolicyVersion,
		RpmLimit:                user.RpmLimit,
		ConcurrencyLimit:        user.ConcurrencyLimit,
		StreamTpsLimit:          user.StreamTpsLimit,
		FirstTokenDelayMs:       user.FirstTokenDelayMs,
		RateLimitBonusExpiresAt: user.RateLimitBonusExpiresAt,
		CacheSchema:             user.CacheSchema,
		CacheExpiresAt:          user.CacheExpiresAt,
	})
}

func (user *UserBase) WriteContext(c *gin.Context) {
	c.Set("role", user.Role)
	common.SetContextKey(c, constant.ContextKeyUserGroup, user.Group)
	common.SetContextKey(c, constant.ContextKeyUserGroups, user.Groups)
	modelLimitEnabled := user.ModelLimitsEnabled && user.Role != common.RoleRootUser
	common.SetContextKey(c, constant.ContextKeyUserModelLimitEnabled, modelLimitEnabled)
	modelLimits := make(map[string]bool, len(user.ModelLimits))
	for _, modelName := range user.ModelLimits {
		modelLimits[modelName] = true
		if normalized := ratio_setting.FormatMatchingModelName(modelName); normalized != "" {
			modelLimits[normalized] = true
		}
	}
	common.SetContextKey(c, constant.ContextKeyUserModelLimit, modelLimits)
	modelBlocklistEnabled := user.ModelBlocklistEnabled && user.Role != common.RoleRootUser
	common.SetContextKey(c, constant.ContextKeyUserModelBlocklistEnabled, modelBlocklistEnabled)
	modelBlocklist := make(map[string]bool, len(user.ModelBlocklist))
	for _, modelName := range user.ModelBlocklist {
		modelBlocklist[modelName] = true
		if normalized := ratio_setting.FormatMatchingModelName(modelName); normalized != "" {
			modelBlocklist[normalized] = true
		}
	}
	common.SetContextKey(c, constant.ContextKeyUserModelBlocklist, modelBlocklist)
	if user.RpmLimit != nil {
		common.SetContextKey(c, constant.ContextKeyUserRpmLimit, *user.RpmLimit)
	}
	if user.ConcurrencyLimit != nil {
		common.SetContextKey(c, constant.ContextKeyUserConcurrencyLimit, *user.ConcurrencyLimit)
	}
	if user.StreamTpsLimit != nil {
		common.SetContextKey(c, constant.ContextKeyUserStreamTpsLimit, *user.StreamTpsLimit)
	}
	if user.FirstTokenDelayMs != nil {
		common.SetContextKey(c, constant.ContextKeyUserFirstTokenDelayMs, *user.FirstTokenDelayMs)
	}
	common.SetContextKey(c, constant.ContextKeyUserQuota, user.Quota)
	common.SetContextKey(c, constant.ContextKeyUserStatus, user.Status)
	common.SetContextKey(c, constant.ContextKeyUserEmail, user.Email)
	common.SetContextKey(c, constant.ContextKeyUserName, user.Username)
	common.SetContextKey(c, constant.ContextKeyUserSetting, user.GetSetting())
}

func (user *UserBase) GetSetting() hostdto.UserSetting {
	setting := hostdto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal setting: %s", err.Error()))
		}
	}
	return setting
}

// getUserCacheKey returns the key for user cache
func getUserCacheKey(userId int) string {
	return fmt.Sprintf("user:%d", userId)
}

func userCacheTTLSeconds() int {
	ttl := common.RedisKeyCacheSeconds()
	if ttl <= 0 {
		return 60
	}
	return ttl
}

// invalidateUserCache clears user cache
func invalidateUserCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RedisDelKey(getUserCacheKey(userId))
}

func populateUserCache(user User) error {
	if !common.RedisEnabled {
		return nil
	}
	if user.Groups == nil || user.ModelLimits == nil || user.ModelBlocklist == nil {
		if err := HydrateUserPolicy(&user); err != nil {
			return err
		}
	}
	base := user.ToBaseUser()
	if err := applyActiveRateLimitBonuses(base); err != nil {
		return err
	}
	return writeUserCache(base, true)
}

// updateUserCache refreshes non-quota user cache fields.
// Quota is maintained by atomic quota delta paths and must not be overwritten
// by stale user snapshots from profile/settings updates.
func updateUserCache(user User) error {
	if !common.RedisEnabled {
		return nil
	}
	if user.Groups == nil || user.ModelLimits == nil || user.ModelBlocklist == nil {
		if err := HydrateUserPolicy(&user); err != nil {
			return err
		}
	}
	base := user.ToBaseUser()
	if err := applyActiveRateLimitBonuses(base); err != nil {
		return err
	}
	return writeUserCache(base, false)
}

// GetUserCache gets complete user cache from hash
func GetUserCache(userId int) (*UserBase, error) {
	// Try getting from Redis first
	userCache, err := cacheGetUserBase(userId)
	if err == nil {
		return userCache, nil
	}

	// Redis misses and read failures both fall back to the shared database. A
	// version fence newer than the database is the one exception: allowing that
	// snapshot would re-authorize a user while a restrictive update is pending.
	user, err := GetUserById(userId, false)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		floor, floorErr := getUserAuthVersionFloor(userId)
		if floorErr == nil && floor > user.AuthVersion {
			return nil, ErrUserAuthCachePending
		}
		policyFloor, policyFloorErr := getUserPolicyVersionFloor(userId)
		if policyFloorErr == nil && policyFloor > user.PolicyVersion {
			return nil, ErrUserAuthCachePending
		}
		if err := populateUserCache(*user); err != nil {
			if errors.Is(err, ErrUserAuthCachePending) {
				return nil, err
			}
			common.SysLog(common.LogText("failed to synchronously populate user cache: %s", err.Error()))
		}
	}
	base := user.ToBaseUser()
	if err := applyActiveRateLimitBonuses(base); err != nil {
		return nil, err
	}
	return base, nil
}

func applyActiveRateLimitBonuses(user *UserBase) error {
	if user == nil || user.Id <= 0 {
		return nil
	}
	rpmBonus, concurrencyBonus, expiresAt, err := GetActiveRedemptionRateBonuses(user.Id)
	if err != nil {
		return err
	}
	if user.RpmLimit != nil && *user.RpmLimit > 0 && rpmBonus > 0 {
		if int64(*user.RpmLimit)+int64(rpmBonus) > math.MaxInt32 {
			return errors.New("active RPM bonus exceeds the supported limit")
		}
		value := *user.RpmLimit + rpmBonus
		user.RpmLimit = &value
	}
	if user.ConcurrencyLimit != nil && *user.ConcurrencyLimit > 0 && concurrencyBonus > 0 {
		if int64(*user.ConcurrencyLimit)+int64(concurrencyBonus) > math.MaxInt32 {
			return errors.New("active concurrency bonus exceeds the supported limit")
		}
		value := *user.ConcurrencyLimit + concurrencyBonus
		user.ConcurrencyLimit = &value
	}
	user.RateLimitBonusExpiresAt = expiresAt
	return nil
}

func cacheGetUserBase(userId int) (*UserBase, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var userCache UserBase
	// Try getting from Redis first
	err := common.RedisHGetObj(getUserCacheKey(userId), &userCache)
	if err != nil {
		return nil, err
	}
	if userCache.Id != userId || userCache.CacheSchema != userCacheSchemaVersion || userCache.AuthVersion <= 0 || userCache.PolicyVersion <= 0 {
		return nil, fmt.Errorf("user cache schema is stale")
	}
	mac, err := userCache.cacheMAC()
	if err != nil || !validAuthCacheMAC(mac, userCache.CacheMAC, userCache.CacheExpiresAt) {
		return nil, fmt.Errorf("user cache integrity check failed")
	}
	floor, err := getUserAuthVersionFloor(userId)
	if err != nil {
		return nil, err
	}
	if floor > userCache.AuthVersion {
		return nil, ErrUserAuthCachePending
	}
	policyFloor, err := getUserPolicyVersionFloor(userId)
	if err != nil {
		return nil, err
	}
	if policyFloor > userCache.PolicyVersion {
		return nil, ErrUserAuthCachePending
	}
	return &userCache, nil
}

// Add atomic quota operations using hash fields.
// 通过守卫式 Lua 脚本执行：哈希不存在时直接跳过（下次读取会从数据库水合），
// 不会像裸 HINCRBY 那样创建只含 Quota 字段的残缺哈希。
func cacheIncrUserQuota(userId int, delta int64) error {
	if !common.RedisEnabled {
		return nil
	}
	_, err := cacheApplyUserQuotaDelta(userId, delta)
	return err
}

func cacheDecrUserQuota(userId int, delta int64) error {
	return cacheIncrUserQuota(userId, -delta)
}

// syncCreditUserQuotaCache 在授信事务（充值/兑换等）提交后同步把增量补进缓存
// 余额。预扣以缓存值为准（存在期间），授信不能绕过它，否则新到账的额度在
// 缓存过期前不可用；缓存未命中无需处理，下次读取会从已提交的数据库余额水合。
func syncCreditUserQuotaCache(userId int, quota int, operation string) {
	if quota <= 0 {
		return
	}
	if err := cacheIncrUserQuota(userId, int64(quota)); err != nil {
		common.SysLog(common.LogText("failed to sync %s credit to user quota cache: %s", operation, err.Error()))
	}
	rearmWalletQuotaReminderIfRecovered(userId)
}

// Helper functions to get individual fields if needed
func getUserGroupCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Group, nil
}

func getUserQuotaCache(userId int) (int, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return 0, err
	}
	return cache.Quota, nil
}

func getUserNameCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Username, nil
}

func getUserSettingCache(userId int) (hostdto.UserSetting, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return hostdto.UserSetting{}, err
	}
	return cache.GetSetting(), nil
}

// RefreshUserGroupCache publishes current user metadata after a group change.
func RefreshUserGroupCache(userId int) error {
	return PublishUserAuthCache(userId)
}

func updateUserEmailCache(userId int, _ string) error {
	return PublishUserAuthCache(userId)
}

// GetUserLanguage returns the user's language preference from cache
// Uses the existing GetUserCache mechanism for efficiency
func GetUserLanguage(userId int) string {
	userCache, err := GetUserCache(userId)
	if err != nil {
		return ""
	}
	return userCache.GetSetting().Language
}
