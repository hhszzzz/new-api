package service

import (
	"container/list"
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/gin-gonic/gin"
)

const (
	distributionRiskDBCacheTTL             = 5 * time.Second
	distributionRiskHoldCacheMaxEntries    = 10000
	distributionRiskHoldCachePruneInterval = time.Minute
	distributionRiskEvidenceSample         = 100
	distributionRiskLeaseTTL               = 180 * time.Second
	distributionRiskIOTimeout              = 100 * time.Millisecond
	distributionRiskDecisionKey            = "distribution-risk-decision"
	distributionRiskRequestKey             = "distribution-risk-request"
)

type DistributionRiskDecision struct {
	Blocked           bool
	Action            string
	RetryAfterSeconds int
	Release           func()
}

type DistributionRiskRequest struct{ Group, Model, Protocol string }

func SetDistributionRiskRequest(c *gin.Context, group, model, protocol string) {
	c.Set(distributionRiskRequestKey, DistributionRiskRequest{Group: group, Model: model, Protocol: protocol})
}

func DistributionRiskDecisionFromContext(c *gin.Context) *DistributionRiskDecision {
	value, _ := c.Get(distributionRiskDecisionKey)
	decision, _ := value.(*DistributionRiskDecision)
	return decision
}

type distributionRiskObservation struct {
	UserID, TokenID                                                                       int
	Group, RawIP, IPPrefix, UserAgent, ClientFamily, Model, Protocol, SessionHash, Member string
	Timestamp                                                                             time.Time
	EndedAt                                                                               *atomic.Int64
}

var distributionRiskObservations = make(chan distributionRiskObservation, 4096)
var distributionRiskDropped atomic.Uint64
var distributionRiskAccepting atomic.Bool

func DistributionRiskDroppedObservations() uint64 { return distributionRiskDropped.Load() }

var distributionRiskHoldCache sync.Map
var distributionRiskHoldCacheMu sync.Mutex
var distributionRiskHoldCacheSize int
var distributionRiskHoldCacheOrder = list.New()
var distributionRiskHoldCacheOrderIndex = map[int]*list.Element{}
var distributionRiskHoldCacheLastPrune atomic.Int64
var distributionRiskLastPrune atomic.Int64

// CheckDistributionRisk performs cached restriction checks and a bounded queue
// write. Aggregation, baseline reads and incident writes belong to the worker.
// Optional metadata keeps existing host callers source-compatible.
func CheckDistributionRisk(c *gin.Context, userID, tokenID int, ip, userAgent, sessionID string, metadata ...DistributionRiskRequest) (*DistributionRiskDecision, error) {
	decision := &DistributionRiskDecision{}
	c.Set(distributionRiskDecisionKey, decision)
	if userID <= 0 || tokenID <= 0 {
		return decision, nil
	}
	setting := distribution_risk_setting.GetSnapshot()
	if setting.Mode == distribution_risk_setting.ModeDisabled {
		return decision, nil
	}
	details, _ := c.Get(distributionRiskRequestKey)
	request, _ := details.(DistributionRiskRequest)
	if len(metadata) > 0 {
		request = metadata[0]
	}
	now := time.Now().UTC()
	if distributionRiskExempt(userID, tokenID, request.Group, now.Unix()) {
		return decision, nil
	}
	if setting.Mode == distribution_risk_setting.ModeEnforce {
		ctx, cancel := context.WithTimeout(c.Request.Context(), distributionRiskIOTimeout)
		held, err := distributionRiskTokenBlocked(ctx, tokenID)
		cancel()
		if err != nil {
			return decision, err
		}
		if held {
			decision.Blocked, decision.Action = true, "hold"
			return decision, nil
		}
		ctx, cancel = context.WithTimeout(c.Request.Context(), distributionRiskIOTimeout)
		expiresAt, err := distributionRiskRateLimitExpiry(ctx, tokenID)
		cancel()
		if err != nil {
			return decision, err
		}
		if expiresAt > now.Unix() {
			decision.Action = "rate_limit"
			ctx, cancel = context.WithTimeout(c.Request.Context(), distributionRiskIOTimeout)
			decision.Blocked, decision.RetryAfterSeconds, decision.Release = acquireDistributionRiskRateLimit(ctx, tokenID, now, setting)
			cancel()
			if decision.Blocked {
				return decision, nil
			}
		}
	}
	if setting.Mode == distribution_risk_setting.ModeShadow {
		decision.Action = "observe"
	}
	distributionRiskEnqueueMu.Lock()
	defer distributionRiskEnqueueMu.Unlock()
	if !distributionRiskAccepting.Load() {
		return decision, nil
	}
	ended := &atomic.Int64{}
	observation := distributionRiskObservation{
		UserID: userID, TokenID: tokenID, Group: trimDistributionRiskValue(request.Group, 128), RawIP: trimDistributionRiskValue(ip, 128),
		IPPrefix: distributionRiskIPPrefix(ip), UserAgent: trimDistributionRiskValue(userAgent, 512),
		ClientFamily: distributionRiskClientFamily(c.Request), Model: trimDistributionRiskValue(request.Model, 128), Protocol: trimDistributionRiskValue(request.Protocol, 64),
		SessionHash: hashDistributionRiskSession(sessionID), Member: common.NewRequestId(), Timestamp: now, EndedAt: ended,
	}
	select {
	case distributionRiskObservations <- observation:
		previous := decision.Release
		var once sync.Once
		decision.Release = func() {
			once.Do(func() {
				ended.Store(time.Now().UnixMilli())
				if previous != nil {
					previous()
				}
			})
		}
	default:
		distributionRiskDropped.Add(1)
	}
	return decision, nil
}
