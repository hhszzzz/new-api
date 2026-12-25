package service

import (
	"container/list"
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/gin-gonic/gin"
)

const (
	distributionRiskEvidenceTTL            = 32 * 24 * time.Hour
	distributionRiskThrottleTTL            = 5 * time.Minute
	distributionRiskDBCacheTTL             = 5 * time.Second
	distributionRiskHoldCacheMaxEntries    = 10_000
	distributionRiskHoldCachePruneInterval = time.Minute
	distributionRiskPruneInterval          = time.Hour
	distributionRiskMaxIPEvidence          = 10_000
	distributionRiskMaxUAEvidence          = 10_000
	distributionRiskMaxSessions            = 10_000
	distributionRiskMaxUserTokens          = 10_000
	distributionRiskEvidenceSample         = 100
)

type DistributionRiskDecision struct {
	Blocked bool
	Release func()
}

type distributionRiskScopeResult struct {
	ScopeKey          string
	DayKey            string
	ScopeKind         string
	ScopeID           int
	UserID            int
	TriggerTokenID    int
	Current           distributionRiskSample
	Score             int
	Level             string
	CategoryScores    map[string]int
	TokenIDs          []int
	TokenIDsTruncated bool
}

type distributionRiskInflightLease struct {
	key    string
	member string
}

var distributionRiskHoldCache sync.Map

var distributionRiskHoldCacheMu sync.Mutex

var distributionRiskHoldCacheSize int

var distributionRiskHoldCacheOrder = list.New()

var distributionRiskHoldCacheOrderIndex = map[int]*list.Element{}

var distributionRiskHoldCacheLastPrune atomic.Int64

var distributionRiskLastPrune atomic.Int64

var distributionRiskPruneOnce sync.Once

// CheckDistributionRisk observes relay traffic after the request has been
// validated. The returned release function closes the small concurrency
// measurement window even when the relay exits early.
func CheckDistributionRisk(c *gin.Context, userID, tokenID int, ip, userAgent, sessionID string) (*DistributionRiskDecision, error) {
	decision := &DistributionRiskDecision{}
	if tokenID <= 0 || userID <= 0 {
		return decision, nil
	}
	if blocked, err := distributionRiskTokenBlocked(c.Request.Context(), tokenID); err != nil {
		common.SysLog(common.LogText("distribution risk hold lookup failed: %s", err.Error()))
	} else if blocked {
		decision.Blocked = true
		return decision, nil
	}
	if common.RedisEnabled && common.RDB != nil {
		throttled, err := common.RDB.Exists(c.Request.Context(), distributionRiskThrottleKey(tokenID)).Result()
		if err == nil && throttled > 0 {
			decision.Blocked = true
			return decision, nil
		}
		if err != nil {
			common.SysLog(common.LogText("distribution risk throttle lookup failed: %s", err.Error()))
		}
	}
	maybePruneDistributionRiskData()
	setting := distribution_risk_setting.GetSnapshot()
	if !setting.Enabled || !common.RedisEnabled || common.RDB == nil {
		return decision, nil
	}

	now := time.Now().UTC()
	date := now.Format("20060102")
	suppressed, err := common.RDB.Exists(c.Request.Context(), distributionRiskSuppressKey("user", userID), distributionRiskSuppressKey("token", tokenID)).Result()
	if err == nil && suppressed > 0 {
		return decision, nil
	}
	if err != nil {
		common.SysLog(common.LogText("distribution risk suppression lookup failed: %s", err.Error()))
	}
	hashedSession := hashDistributionRiskSession(sessionID)
	scopes := []struct {
		kind string
		id   int
	}{
		{kind: "user", id: userID},
		{kind: "token", id: tokenID},
	}
	var releaseOnce sync.Once
	var leases []distributionRiskInflightLease
	results := make([]distributionRiskScopeResult, 0, len(scopes))
	requestMember := c.GetString(common.RequestIdKey)
	if requestMember == "" {
		requestMember = common.NewRequestId()
	}
	for _, scope := range scopes {
		result, releaseKey, releaseMember, err := observeDistributionRiskScope(c.Request.Context(), scope.kind, scope.id, tokenID, userID, date, now, ip, userAgent, hashedSession, requestMember)
		if err != nil {
			for _, lease := range leases {
				_ = common.RDB.Eval(context.Background(), distributionRiskReleaseScript, []string{lease.key}, lease.member).Err()
			}
			common.SysLog(common.LogText("distribution risk observation failed: %s", err.Error()))
			return decision, nil
		}
		leases = append(leases, distributionRiskInflightLease{key: releaseKey, member: releaseMember})
		baseline, err := loadDistributionRiskBaseline(c.Request.Context(), result.ScopeKey, now)
		if err != nil {
			common.SysLog(common.LogText("distribution risk baseline lookup failed: %s", err.Error()))
			continue
		}
		if baseline.Days < setting.MinActiveDays || baseline.Requests < setting.MinRequests {
			continue
		}
		evaluateDistributionRisk(&result, baseline, setting)
		if result.Score >= 60 {
			_ = common.RDB.Set(c.Request.Context(), distributionRiskFlaggedDayKey(result.ScopeKey, date), "1", distributionRiskEvidenceTTL).Err()
			results = append(results, result)
		}
	}
	decision.Release = func() {
		releaseOnce.Do(func() {
			for _, lease := range leases {
				if err := common.RDB.Eval(context.Background(), distributionRiskReleaseScript, []string{lease.key}, lease.member).Err(); err != nil {
					common.SysLog(common.LogText("distribution risk concurrency release failed: %s", err.Error()))
				}
			}
		})
	}
	if len(results) == 0 {
		return decision, nil
	}
	mode := distribution_risk_setting.CurrentMode()
	for index := range results {
		result := &results[index]
		persistent := result.Level == "high" && result.Score >= 80 && countPositiveDistributionRiskCategories(result.CategoryScores) >= 2
		_, _, err := persistDistributionRiskEvent(c.Request.Context(), result, mode, persistent && mode == distribution_risk_setting.ModeEnforce)
		if err != nil {
			common.SysLog(common.LogText("distribution risk event write failed: %s", err.Error()))
			continue
		}
		if mode != distribution_risk_setting.ModeEnforce {
			continue
		}
		if persistent {
			for _, id := range result.TokenIDs {
				storeDistributionRiskHoldCache(id, distributionRiskHoldCacheEntry{held: true, expiresAt: time.Now().Add(distributionRiskDBCacheTTL)})
			}
			decision.Blocked = slicesContainsInt(result.TokenIDs, tokenID)
		} else if result.Score >= 60 {
			currentTokenThrottled := false
			for _, id := range result.TokenIDs {
				if err := common.RDB.Set(c.Request.Context(), distributionRiskThrottleKey(id), "1", distributionRiskThrottleTTL).Err(); err != nil {
					common.SysLog(common.LogText("distribution risk throttle write failed: %s", err.Error()))
				} else if id == tokenID {
					currentTokenThrottled = true
				}
			}
			decision.Blocked = decision.Blocked || currentTokenThrottled
		}
	}
	return decision, nil
}

func evaluateDistributionRisk(result *distributionRiskScopeResult, baseline distributionRiskBaseline, setting distribution_risk_setting.DistributionRiskSetting) {
	currentStats := result.Current
	categories := map[string]int{
		"network": assessDistributionRiskCategory(currentStats.IPs, baseline.P95IPs, baseline.P99IPs, setting.IPFloor),
		"client":  assessDistributionRiskCategory(currentStats.UserAgents, baseline.P95UserAgents, baseline.P99UserAgents, setting.UserAgentFloor),
		"session": assessDistributionRiskCategory(currentStats.Sessions, baseline.P95Sessions, baseline.P99Sessions, setting.SessionFloor),
	}
	rateRisk := assessDistributionRiskCategory(currentStats.PeakRate, baseline.P95PeakRate, baseline.P99PeakRate, setting.RequestsPerMinute)
	concurrencyRisk := assessDistributionRiskCategory(currentStats.PeakConcurrent, baseline.P95Concurrent, baseline.P99Concurrent, setting.ConcurrencyFloor)
	categories["activity"] = max(rateRisk, concurrencyRisk)
	score := 0
	categoryCount := 0
	for _, severity := range categories {
		score += severity
		if severity > 0 {
			categoryCount++
		}
	}
	result.Score = min(score, 100)
	result.CategoryScores = categories
	if result.Score >= 80 && categoryCount >= 2 {
		result.Level = "high"
	} else if result.Score >= 60 {
		result.Level = "medium"
	} else {
		result.Level = "low"
	}
}

func assessDistributionRiskCategory(value, p95, p99, floor int) int {
	if value >= floor*3 || (p99 > 0 && value > p99*2) {
		return 50
	}
	if value >= floor*2 || (p99 > 0 && value > p99) {
		return 30
	}
	if value >= floor || (p95 > 0 && value > p95) {
		return 15
	}
	return 0
}

func countPositiveDistributionRiskCategories(categories map[string]int) int {
	count := 0
	for _, score := range categories {
		if score > 0 {
			count++
		}
	}
	return count
}

func slicesContainsInt(values []int, target int) bool {
	return slices.Contains(values, target)
}
