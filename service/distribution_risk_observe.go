package service

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/clientpolicy"
	"github.com/QuantumNous/new-api/setting/distribution_risk_setting"
	"github.com/go-redis/redis/v8"
)

// Last-seen sorted sets are bounded and expire after 20 idle minutes. Their
// scores retain the configured 1-60 minute window while traffic stays active.
// Daily cardinalities use fixed-size HyperLogLogs with a 48 hour lifetime.
const distributionRiskObserveScript = `
local now, cutoff = tonumber(ARGV[1]), tonumber(ARGV[2])
for i=1,7 do
 redis.call('ZREMRANGEBYSCORE',KEYS[i],'-inf',cutoff)
 local value = ARGV[i+2]
 if value ~= '' then
  redis.call('ZADD',KEYS[i],now,value)
	 local cap=2048
	 if i == 7 then cap=10000 end
	 if redis.call('ZCARD',KEYS[i]) > cap then redis.call('ZREMRANGEBYRANK',KEYS[i],0,0) end
 end
 redis.call('EXPIRE',KEYS[i],1200)
end
redis.call('ZREMRANGEBYSCORE',KEYS[8],'-inf',now-86400000)
redis.call('ZADD',KEYS[8],now,ARGV[10])
redis.call('EXPIRE',KEYS[8],172800)
local expired=redis.call('ZRANGEBYSCORE',KEYS[9],'-inf',now)
for _,member in ipairs(expired) do redis.call('HDEL',KEYS[13],member) end
redis.call('ZREMRANGEBYSCORE',KEYS[9],'-inf',now)
redis.call('ZADD',KEYS[9],ARGV[12],ARGV[11])
redis.call('EXPIRE',KEYS[9],180)
redis.call('HSET',KEYS[13],ARGV[11],ARGV[3])
redis.call('EXPIRE',KEYS[13],180)
local active_prefixes={}
for _,member in ipairs(redis.call('ZRANGE',KEYS[9],0,-1)) do
 local prefix=redis.call('HGET',KEYS[13],member)
 if prefix and prefix ~= '' then active_prefixes[prefix]=true end
end
local active_prefix_count=0
for _ in pairs(active_prefixes) do active_prefix_count=active_prefix_count+1 end
local second = tostring(math.floor(now/1000))
redis.call('HINCRBY',KEYS[10],second,1)
local rpm=0
for _,field in ipairs(redis.call('HKEYS',KEYS[10])) do
 if tonumber(field) <= math.floor(now/1000)-60 then redis.call('HDEL',KEYS[10],field)
 else rpm=rpm+tonumber(redis.call('HGET',KEYS[10],field)) end
end
redis.call('EXPIRE',KEYS[10],1200)
	local minute=tostring(math.floor(now/60000))
	local cutoff_minute=math.floor(cutoff/60000)
	if rpm > tonumber(redis.call('HGET',KEYS[15],minute) or '0') then redis.call('HSET',KEYS[15],minute,rpm) end
	local peak_rpm=0
	for _,field in ipairs(redis.call('HKEYS',KEYS[15])) do
	 if tonumber(field) < cutoff_minute then redis.call('HDEL',KEYS[15],field)
	 else peak_rpm=math.max(peak_rpm,tonumber(redis.call('HGET',KEYS[15],field))) end
	end
	local inflight=redis.call('ZCARD',KEYS[9])
	if inflight > tonumber(redis.call('HGET',KEYS[16],minute) or '0') then redis.call('HSET',KEYS[16],minute,inflight) end
	local peak_concurrent=0
	for _,field in ipairs(redis.call('HKEYS',KEYS[16])) do
	 if tonumber(field) < cutoff_minute then redis.call('HDEL',KEYS[16],field)
	 else peak_concurrent=math.max(peak_concurrent,tonumber(redis.call('HGET',KEYS[16],field))) end
	end
	redis.call('EXPIRE',KEYS[15],1200)
	redis.call('EXPIRE',KEYS[16],1200)
if ARGV[3] ~= '' then redis.call('PFADD',KEYS[11],ARGV[3]) end
if ARGV[5] ~= '' then redis.call('PFADD',KEYS[12],ARGV[5]) end
redis.call('EXPIRE',KEYS[11],172800)
redis.call('EXPIRE',KEYS[12],172800)
redis.call('SADD',KEYS[14],ARGV[10])
redis.call('EXPIRE',KEYS[14],172800)
	return {redis.call('ZCARD',KEYS[1]),active_prefix_count,redis.call('ZCOUNT',KEYS[3],now-60000,'+inf'),redis.call('ZCOUNT',KEYS[4],now-60000,'+inf'),peak_rpm,peak_concurrent,math.min(24,redis.call('ZCARD',KEYS[8])),redis.call('PFCOUNT',KEYS[11]),redis.call('PFCOUNT',KEYS[12]),redis.call('SCARD',KEYS[14])}
`

type distributionRiskWindow struct {
	values                       [7]map[string]int64
	hours                        map[string]int64
	seconds                      map[int64]int
	peaks                        map[int64][2]int
	leases                       map[string]distributionRiskObservation
	last                         time.Time
	daily                        model.DistributionRiskDailyStat
	dailyPrefixes, dailyFamilies map[string]struct{}
}

type distributionRiskWorker struct {
	windows       map[string]*distributionRiskWindow
	baselines     map[string]distributionRiskBaseline
	baselineUntil map[string]time.Time
	dedupe        map[string]time.Time
}

func newDistributionRiskWorker() *distributionRiskWorker {
	return &distributionRiskWorker{windows: make(map[string]*distributionRiskWindow), baselines: make(map[string]distributionRiskBaseline), baselineUntil: make(map[string]time.Time), dedupe: make(map[string]time.Time)}
}

// StartDistributionRiskWorker returns a stop function that drains accepted
// observations and flushes daily deltas before the database is closed.
func StartDistributionRiskWorker(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	worker := newDistributionRiskWorker()
	RefreshDistributionRiskExemptions()
	distributionRiskAccepting.Store(true)
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		lastRefresh, lastFlush := time.Now(), time.Now()
		for {
			select {
			case observation := <-distributionRiskObservations:
				worker.observe(observation)
			batch:
				for range 255 {
					select {
					case observation := <-distributionRiskObservations:
						worker.observe(observation)
					default:
						break batch
					}
				}
			case now := <-ticker.C:
				worker.releaseFinished(now)
				if now.Sub(lastRefresh) >= 5*time.Second {
					RefreshDistributionRiskExemptions()
					lastRefresh = now
				}
				if now.Sub(lastFlush) >= 30*time.Second {
					worker.flush(now)
					maybePruneDistributionRiskData()
					lastFlush = now
				}
			case <-ctx.Done():
				distributionRiskEnqueueMu.Lock()
				distributionRiskAccepting.Store(false)
				distributionRiskEnqueueMu.Unlock()
				for {
					select {
					case observation := <-distributionRiskObservations:
						worker.observe(observation)
					default:
						worker.releaseFinished(time.Now())
						worker.flush(time.Now())
						return
					}
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (w *distributionRiskWorker) observe(observation distributionRiskObservation) {
	s := distribution_risk_setting.GetSnapshot()
	if s.Mode == distribution_risk_setting.ModeDisabled || distributionRiskExempt(observation.UserID, observation.TokenID, observation.Group, time.Now().Unix()) {
		return
	}
	for _, scope := range []struct {
		kind string
		id   int
	}{{"token", observation.TokenID}, {"user", observation.UserID}} {
		key := fmt.Sprintf("dr:v2:{%s:%d}", scope.kind, scope.id)
		window := w.windows[key]
		if window == nil {
			if len(w.windows) >= 10000 {
				distributionRiskDropped.Add(1)
				continue
			}
			window = &distributionRiskWindow{hours: make(map[string]int64), seconds: make(map[int64]int), peaks: make(map[int64][2]int), leases: make(map[string]distributionRiskObservation), dailyPrefixes: make(map[string]struct{}), dailyFamilies: make(map[string]struct{})}
			for i := range window.values {
				window.values[i] = make(map[string]int64)
			}
			w.windows[key] = window
		}
		date := observation.Timestamp.Format("20060102")
		if window.daily.Day != date {
			if window.daily.Requests > 0 {
				if err := model.AddDistributionRiskDailyStat(window.daily); err != nil {
					common.SysError(fmt.Sprintf("distribution risk daily flush failed: %v", err))
					continue
				}
			}
			window.daily = model.DistributionRiskDailyStat{ScopeKind: scope.kind, ScopeID: scope.id, Day: date}
			clear(window.dailyPrefixes)
			clear(window.dailyFamilies)
		}
		window.last = observation.Timestamp
		sample := window.observe(observation, s.ShortWindowMinutes)
		dailyPrefixes, dailyFamilies := len(window.dailyPrefixes), len(window.dailyFamilies)
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			values := []any{observation.Timestamp.UnixMilli(), observation.Timestamp.Add(-time.Duration(s.ShortWindowMinutes) * time.Minute).UnixMilli(), observation.IPPrefix, observation.RawIP, observation.ClientFamily, observation.Model + "/" + observation.Protocol, observation.UserAgent, observation.SessionHash, strconv.Itoa(observation.TokenID), observation.Timestamp.Format("2006010215"), observation.Member, distributionRiskObservationExpiry(observation)}
			response, err := common.RDB.Eval(ctx, distributionRiskObserveScript, distributionRiskObservationKeys(key, date), values...).Slice()
			cancel()
			if err == nil && len(response) == 10 {
				sample.IPPrefixes = int(toDistributionRiskInt(response[0]))
				sample.ConcurrentIPPrefixes = int(toDistributionRiskInt(response[1]))
				sample.ClientFamilies = int(toDistributionRiskInt(response[2]))
				sample.Models = int(toDistributionRiskInt(response[3]))
				sample.PeakRate = max(sample.PeakRate, int(toDistributionRiskInt(response[4])))
				sample.PeakConcurrent = max(sample.PeakConcurrent, int(toDistributionRiskInt(response[5])))
				sample.ActiveHours = int(toDistributionRiskInt(response[6]))
				dailyPrefixes, dailyFamilies = int(toDistributionRiskInt(response[7])), int(toDistributionRiskInt(response[8]))
				window.daily.ActiveHours = max(window.daily.ActiveHours, int(toDistributionRiskInt(response[9])))
			}
		}
		window.daily.Requests++
		window.daily.UniqueIPPrefixes = max(window.daily.UniqueIPPrefixes, dailyPrefixes)
		window.daily.UniqueClientFamilies = max(window.daily.UniqueClientFamilies, dailyFamilies)
		window.daily.ActiveHours = max(window.daily.ActiveHours, window.dayActiveHours(date))
		window.daily.PeakRPM = max(window.daily.PeakRPM, sample.PeakRate)
		window.daily.PeakConcurrent = max(window.daily.PeakConcurrent, sample.PeakConcurrent)
		window.daily.UpdatedAt = observation.Timestamp.Unix()
		baseline := w.baselines[key]
		if !observation.Timestamp.Before(w.baselineUntil[key]) {
			if loaded, err := loadDistributionRiskBaseline(scope.kind, scope.id, observation.Timestamp); err == nil {
				baseline = loaded
				w.baselines[key] = loaded
				w.baselineUntil[key] = observation.Timestamp.Add(5 * time.Minute)
			}
		}
		result := distributionRiskScopeResult{ScopeKey: key, ScopeKind: scope.kind, ScopeID: scope.id, UserID: observation.UserID, TriggerTokenID: observation.TokenID, Current: sample, TokenIDs: []int{observation.TokenID}}
		evaluateDistributionRisk(&result, baseline, s)
		if result.Score < s.AlertScore {
			continue
		}
		window.daily.Flagged = true
		// A user aggregate can affect other tokens only with explicit opt-in and
		// evidence of multiple contributing tokens in this same short window.
		if scope.kind == "user" {
			if !s.CascadeUserTokens || result.Score < s.HoldScore {
				continue
			}
			result.TokenIDs = observedDistributionRiskTokenIDs(key, observation.Timestamp, window.tokenIDs(), observation.TokenID, s.ShortWindowMinutes)
			if len(result.TokenIDs) < 2 {
				continue
			}
		}
		action := distributionRiskAction(s.Mode, result.Score, s)
		dedupe := fmt.Sprintf("%s:%d:%s:%s", key, observation.TokenID, s.Mode, action)
		if observation.Timestamp.Before(w.dedupe[dedupe]) {
			continue
		}
		created, err := persistDistributionRiskEvent(&result, window, s, observation.Timestamp)
		if err != nil {
			common.SysError(fmt.Sprintf("distribution risk incident failed: %v", err))
			continue
		}
		if created {
			w.dedupe[dedupe] = observation.Timestamp.Add(time.Duration(s.ShortWindowMinutes) * time.Minute)
		}
	}
}

func distributionRiskObservationKeys(key, date string) []string {
	return []string{key + ":prefixes", key + ":ips", key + ":families", key + ":models", key + ":agents", key + ":sessions", key + ":tokens", key + ":hours", key + ":inflight", key + ":rpm", key + ":day:" + date + ":prefixes", key + ":day:" + date + ":families", key + ":inflight:prefix", key + ":day:" + date + ":hours", key + ":peak:rpm", key + ":peak:concurrency"}
}

func distributionRiskObservationExpiry(o distributionRiskObservation) int64 {
	expiry := o.Timestamp.Add(distributionRiskLeaseTTL).UnixMilli()
	if end := o.EndedAt.Load(); end > 0 {
		expiry = min(expiry, end)
	}
	return expiry
}

func (w *distributionRiskWindow) observe(o distributionRiskObservation, minutes int) distributionRiskSample {
	now, cutoff := o.Timestamp.UnixMilli(), o.Timestamp.Add(-time.Duration(minutes)*time.Minute).UnixMilli()
	limits := [...]int{1000, 100, 100, 100, 100, 100, 100}
	for i, value := range []string{o.IPPrefix, o.RawIP, o.ClientFamily, o.Model + "/" + o.Protocol, o.UserAgent, o.SessionHash, strconv.Itoa(o.TokenID)} {
		for member, last := range w.values[i] {
			if last <= cutoff {
				delete(w.values[i], member)
			}
		}
		if value != "" && (len(w.values[i]) < limits[i] || w.values[i][value] > 0) {
			w.values[i][value] = now
		}
	}
	w.hours[o.Timestamp.Format("2006010215")] = now
	for hour, last := range w.hours {
		if last <= now-int64(24*time.Hour/time.Millisecond) {
			delete(w.hours, hour)
		}
	}
	if o.IPPrefix != "" && len(w.dailyPrefixes) < 2048 {
		w.dailyPrefixes[o.IPPrefix] = struct{}{}
	}
	if o.ClientFamily != "" && len(w.dailyFamilies) < 2048 {
		w.dailyFamilies[o.ClientFamily] = struct{}{}
	}
	w.seconds[o.Timestamp.Unix()]++
	rate := 0
	for second, count := range w.seconds {
		if second <= o.Timestamp.Unix()-60 {
			delete(w.seconds, second)
		} else {
			rate += count
		}
	}
	for member, lease := range w.leases {
		if distributionRiskObservationExpiry(lease) <= now {
			delete(w.leases, member)
		}
	}
	if len(w.leases) < 10001 {
		w.leases[o.Member] = o
	}
	peak := w.peaks[o.Timestamp.Unix()/60]
	peak[0], peak[1] = max(peak[0], rate), max(peak[1], len(w.leases))
	w.peaks[o.Timestamp.Unix()/60] = peak
	sample := distributionRiskSample{IPPrefixes: len(w.values[0]), ActiveHours: min(24, len(w.hours))}
	activePrefixes := make(map[string]struct{})
	for _, lease := range w.leases {
		if lease.IPPrefix != "" && lease.EndedAt.Load() == 0 && distributionRiskObservationExpiry(lease) > now {
			activePrefixes[lease.IPPrefix] = struct{}{}
		}
	}
	sample.ConcurrentIPPrefixes = len(activePrefixes)
	for _, last := range w.values[2] {
		if last > now-60000 {
			sample.ClientFamilies++
		}
	}
	for _, last := range w.values[3] {
		if last > now-60000 {
			sample.Models++
		}
	}
	for minute, value := range w.peaks {
		if minute*60000 <= cutoff {
			delete(w.peaks, minute)
		} else {
			sample.PeakRate = max(sample.PeakRate, value[0])
			sample.PeakConcurrent = max(sample.PeakConcurrent, value[1])
		}
	}
	return sample
}

func observedDistributionRiskTokenIDs(scopeKey string, now time.Time, local []int, triggerTokenID, windowMinutes int) []int {
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		key := distributionRiskObservationKeys(scopeKey, now.Format("20060102"))[6]
		minimum := now.Add(-time.Duration(windowMinutes) * time.Minute).UnixMilli()
		values, err := common.RDB.ZRangeByScore(ctx, key, &redis.ZRangeBy{Min: strconv.FormatInt(minimum, 10), Max: "+inf"}).Result()
		cancel()
		if err == nil {
			ids := make([]int, 0, len(values)+1)
			for _, value := range values {
				if id, err := strconv.Atoi(value); err == nil && id > 0 {
					ids = append(ids, id)
				}
			}
			if triggerTokenID > 0 {
				ids = append(ids, triggerTokenID)
			}
			slices.Sort(ids)
			return slices.Compact(ids)
		}
	}
	if triggerTokenID > 0 && !slices.Contains(local, triggerTokenID) {
		local = append(local, triggerTokenID)
	}
	return local
}

func (w *distributionRiskWindow) dayActiveHours(date string) int {
	count := 0
	for hour := range w.hours {
		if strings.HasPrefix(hour, date) {
			count++
		}
	}
	return count
}

func (w *distributionRiskWindow) tokenIDs() []int {
	ids := make([]int, 0, len(w.values[6]))
	for raw := range w.values[6] {
		if id, err := strconv.Atoi(raw); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (w *distributionRiskWorker) releaseFinished(now time.Time) {
	for key, window := range w.windows {
		var members []redis.Z
		for member, observation := range window.leases {
			if observation.EndedAt.Load() > 0 || now.Sub(observation.Timestamp) >= distributionRiskLeaseTTL {
				members = append(members, redis.Z{Score: float64(distributionRiskObservationExpiry(observation)), Member: member})
				delete(window.leases, member)
			}
		}
		if len(members) > 0 && common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			entries := make([]*redis.Z, len(members))
			for i := range members {
				entries[i] = &members[i]
			}
			_ = common.RDB.ZAddXX(ctx, key+":inflight", entries...).Err()
			cancel()
		}
	}
}

func (w *distributionRiskWorker) flush(now time.Time) {
	for key, window := range w.windows {
		if window.daily.Requests > 0 {
			if err := model.AddDistributionRiskDailyStat(window.daily); err != nil {
				common.SysError(fmt.Sprintf("distribution risk daily flush failed: %v", err))
				continue
			}
			window.daily.Requests = 0
		}
		if now.Sub(window.last) > 48*time.Hour {
			delete(w.windows, key)
			delete(w.baselines, key)
			delete(w.baselineUntil, key)
		}
	}
	for key, expiry := range w.dedupe {
		if !now.Before(expiry) {
			delete(w.dedupe, key)
		}
	}
}

func distributionRiskIPPrefix(raw string) string {
	address, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	address = address.Unmap().WithZone("")
	bits := 56
	if address.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(address, bits).Masked().String()
}

func distributionRiskClientFamily(request *http.Request) string {
	if family := clientpolicy.Detect(request); family != clientpolicy.ClientUnknown {
		return family
	}
	ua := strings.ToLower(strings.TrimSpace(request.UserAgent()))
	product, _, _ := strings.Cut(ua, " ")
	product, _, _ = strings.Cut(product, "/")
	if product == "" {
		return "unknown"
	}
	return trimDistributionRiskValue(product, 64)
}

func hashDistributionRiskSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(sessionID) > 4096 {
		return ""
	}
	return common.GenerateHMACWithKey([]byte("distribution-risk-session-v1:"+common.SessionSecret), sessionID)
}

func trimDistributionRiskValue(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		value = value[:limit]
	}
	return strings.ToValidUTF8(value, "")
}

func toDistributionRiskInt(value any) int64 {
	switch value := value.(type) {
	case int64:
		return value
	case string:
		parsed, _ := strconv.ParseInt(value, 10, 64)
		return parsed
	}
	return 0
}
