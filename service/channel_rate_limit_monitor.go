package service

import (
	"sort"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const channelRateLimitObservationKey = "channel_rate_limit_observation"

type channelRateLimitSnapshot struct {
	ChannelID                int
	UserId                   int
	AggregateRPMLimit        int
	AggregateConcurrency     int
	AggregateUserRPMLimit    int
	AggregateUserConcurrency int
	AggregatePriority        int
	ChannelRPMLimit          int
	ChannelConcurrency       int
	ChannelUserRPMLimit      int
	ChannelUserConcurrency   int
	ChannelPriority          int
	ModelConcurrencyLimit    int
}

type channelRateLimitRejection struct {
	ChannelID int
	UserId    int
	Layer     string
	Pool      string
	Scope     string
}

type ChannelRateLimitObservation struct {
	mu sync.Mutex

	channels      map[int]channelRateLimitSnapshot
	skipped       []channelRateLimitRejection
	leaseAcquired int
	leaseRenewed  int
	leaseReleased int
	queueWait     time.Duration
	queueWaited   int
	soupGrants    int
	redisFailOpen map[string]bool
}

func (o *ChannelRateLimitObservation) noteQueueWait(wait time.Duration) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.queueWait += wait
	o.queueWaited++
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) noteSoupGrant() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.soupGrants++
	o.mu.Unlock()
}

func channelRateLimitObservation(c *gin.Context) *ChannelRateLimitObservation {
	if c == nil {
		return nil
	}
	if value, ok := c.Get(channelRateLimitObservationKey); ok {
		if observation, valid := value.(*ChannelRateLimitObservation); valid && observation != nil {
			return observation
		}
	}
	observation := &ChannelRateLimitObservation{}
	c.Set(channelRateLimitObservationKey, observation)
	return observation
}

func (o *ChannelRateLimitObservation) noteSnapshot(snapshot channelRateLimitSnapshot) {
	if o == nil || snapshot.ChannelID <= 0 {
		return
	}
	o.mu.Lock()
	if o.channels == nil {
		o.channels = make(map[int]channelRateLimitSnapshot)
	}
	o.channels[snapshot.ChannelID] = snapshot
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) noteRejected(channelID, userId int, layer, pool string) {
	o.noteRejectedInScope(channelID, userId, layer, pool, "")
}

// noteRejectedInScope records a rejection and which limit layer produced it
// ("aggregate", "channel", or "" when the layer is not distinguishable).
func (o *ChannelRateLimitObservation) noteRejectedInScope(channelID, userId int, layer, pool, scope string) {
	if o == nil || channelID <= 0 || layer == "" {
		return
	}
	o.mu.Lock()
	o.skipped = append(o.skipped, channelRateLimitRejection{ChannelID: channelID, UserId: userId, Layer: layer, Pool: pool, Scope: scope})
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) noteLeaseAcquired() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.leaseAcquired++
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) noteLeaseRenewed() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.leaseRenewed++
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) noteLeaseReleased() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.leaseReleased++
	o.mu.Unlock()
}

func (o *ChannelRateLimitObservation) rejectionLayer() string {
	if o == nil {
		return ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	hasRPM := false
	hasConcurrency := false
	for _, rejection := range o.skipped {
		switch rejection.Layer {
		case "rpm":
			hasRPM = true
		case "concurrency":
			hasConcurrency = true
		}
	}
	switch {
	case hasRPM && hasConcurrency:
		return "mixed"
	case hasRPM:
		return "rpm"
	case hasConcurrency:
		return "concurrency"
	default:
		return ""
	}
}

func ChannelRateLimitWasConcurrencyBlocked(c *gin.Context, channelID int) bool {
	if c == nil || channelID <= 0 {
		return false
	}
	value, ok := c.Get(channelRateLimitObservationKey)
	if !ok {
		return false
	}
	observation, ok := value.(*ChannelRateLimitObservation)
	if !ok || observation == nil {
		return false
	}
	observation.mu.Lock()
	defer observation.mu.Unlock()
	for _, rejection := range observation.skipped {
		if rejection.ChannelID == channelID && rejection.Layer == "concurrency" && rejection.Pool != "model" {
			return true
		}
	}
	return false
}

func (o *ChannelRateLimitObservation) noteRedisFailOpen(component string) {
	if o == nil || component == "" {
		return
	}
	o.mu.Lock()
	if o.redisFailOpen == nil {
		o.redisFailOpen = make(map[string]bool)
	}
	o.redisFailOpen[component] = true
	o.mu.Unlock()
}

func AppendChannelRateLimitAdminInfo(c *gin.Context, other *model.LogOther) {
	if c == nil || other == nil {
		return
	}
	value, ok := c.Get(channelRateLimitObservationKey)
	if !ok {
		return
	}
	observation, ok := value.(*ChannelRateLimitObservation)
	if !ok || observation == nil {
		return
	}

	observation.mu.Lock()
	defer observation.mu.Unlock()
	if len(observation.channels) == 0 && len(observation.skipped) == 0 && len(observation.redisFailOpen) == 0 && observation.queueWaited == 0 && observation.soupGrants == 0 {
		return
	}

	info := make(map[string]any)
	if len(observation.channels) > 0 {
		ids := make([]int, 0, len(observation.channels))
		for id := range observation.channels {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		channels := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			snapshot := observation.channels[id]
			entry := map[string]any{"channel_id": snapshot.ChannelID}
			if snapshot.UserId > 0 {
				entry["user_id"] = snapshot.UserId
			}
			if snapshot.ChannelRPMLimit > 0 {
				entry["rpm_limit"] = snapshot.ChannelRPMLimit
				entry["channel_rpm_limit"] = snapshot.ChannelRPMLimit
			}
			if snapshot.ChannelConcurrency > 0 {
				entry["concurrency_limit"] = snapshot.ChannelConcurrency
				entry["channel_concurrency_limit"] = snapshot.ChannelConcurrency
			}
			if snapshot.ChannelUserRPMLimit > 0 {
				entry["user_rpm_limit"] = snapshot.ChannelUserRPMLimit
				entry["channel_user_rpm_limit"] = snapshot.ChannelUserRPMLimit
			}
			if snapshot.ChannelUserConcurrency > 0 {
				entry["user_concurrency_limit"] = snapshot.ChannelUserConcurrency
				entry["channel_user_concurrency_limit"] = snapshot.ChannelUserConcurrency
			}
			if snapshot.AggregateRPMLimit > 0 {
				entry["aggregate_rpm_limit"] = snapshot.AggregateRPMLimit
			}
			if snapshot.AggregateConcurrency > 0 {
				entry["aggregate_concurrency_limit"] = snapshot.AggregateConcurrency
			}
			if snapshot.AggregateUserRPMLimit > 0 {
				entry["aggregate_user_rpm_limit"] = snapshot.AggregateUserRPMLimit
			}
			if snapshot.AggregateUserConcurrency > 0 {
				entry["aggregate_user_concurrency_limit"] = snapshot.AggregateUserConcurrency
			}
			if snapshot.ChannelPriority != 0 {
				entry["priority"] = snapshot.ChannelPriority
			}
			if snapshot.ModelConcurrencyLimit > 0 {
				entry["model_concurrency_limit"] = snapshot.ModelConcurrencyLimit
			}
			if snapshot.AggregatePriority != 0 {
				entry["aggregate_priority"] = snapshot.AggregatePriority
			}
			channels = append(channels, entry)
		}
		info["channels"] = channels
	}
	if len(observation.skipped) > 0 {
		skipped := make([]map[string]any, 0, len(observation.skipped))
		for _, rejection := range observation.skipped {
			entry := map[string]any{
				"channel_id": rejection.ChannelID,
				"layer":      rejection.Layer,
			}
			if rejection.UserId > 0 {
				entry["user_id"] = rejection.UserId
			}
			if rejection.Pool != "" {
				entry["pool"] = rejection.Pool
			}
			if rejection.Scope != "" {
				entry["scope"] = rejection.Scope
			}
			skipped = append(skipped, entry)
		}
		info["skipped_candidates"] = skipped
		info["fallback_count"] = len(skipped)
	}
	if observation.leaseAcquired > 0 || observation.leaseRenewed > 0 || observation.leaseReleased > 0 {
		info["lease_lifecycle"] = map[string]int{
			"acquired": observation.leaseAcquired,
			"renewed":  observation.leaseRenewed,
			"released": observation.leaseReleased,
		}
	}
	if len(observation.redisFailOpen) > 0 {
		failOpen := make(map[string]bool, len(observation.redisFailOpen))
		for component, enabled := range observation.redisFailOpen {
			failOpen[component] = enabled
		}
		info["redis_fail_open"] = failOpen
	}
	if observation.queueWaited > 0 || observation.soupGrants > 0 {
		admission := map[string]any{
			"queued_requests": observation.queueWaited,
			"average_wait_ms": observation.queueWait.Milliseconds() / max(1, int64(observation.queueWaited)),
			"soup_grants":     observation.soupGrants,
		}
		for _, rejection := range observation.skipped {
			if rejection.Layer != "concurrency" {
				continue
			}
			switch rejection.Pool {
			case "queue_timeout":
				admission["timeouts"] = 1
			case "queue_full":
				admission["queue_full"] = 1
			}
		}
		info["admission"] = admission
	}

	other.SetAdmin("channel_rate_limits", info)
}
