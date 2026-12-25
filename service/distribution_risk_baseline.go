package service

import (
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

type distributionRiskSample struct {
	IPs            int `json:"ips"`
	UserAgents     int `json:"user_agents"`
	Sessions       int `json:"sessions"`
	PeakRate       int `json:"peak_rate"`
	PeakConcurrent int `json:"peak_concurrent"`
	Requests       int `json:"requests"`
}

type distributionRiskBaseline struct {
	Days          int `json:"days"`
	Requests      int `json:"requests"`
	P95IPs        int `json:"p95_ips"`
	P99IPs        int `json:"p99_ips"`
	P95UserAgents int `json:"p95_user_agents"`
	P99UserAgents int `json:"p99_user_agents"`
	P95Sessions   int `json:"p95_sessions"`
	P99Sessions   int `json:"p99_sessions"`
	P95PeakRate   int `json:"p95_peak_rate"`
	P99PeakRate   int `json:"p99_peak_rate"`
	P95Concurrent int `json:"p95_peak_concurrent"`
	P99Concurrent int `json:"p99_peak_concurrent"`
}

func loadDistributionRiskBaseline(ctx context.Context, scopeKey string, now time.Time) (distributionRiskBaseline, error) {
	cacheKey := scopeKey + ":baseline"
	if cached, err := common.RDB.Get(ctx, cacheKey).Bytes(); err == nil {
		var baseline distributionRiskBaseline
		if common.Unmarshal(cached, &baseline) == nil {
			return baseline, nil
		}
	} else if !errors.Is(err, redis.Nil) {
		return distributionRiskBaseline{}, err
	}
	type sampleCommands struct {
		ips, agents, sessions              *redis.IntCmd
		requests, peakRate, peakConcurrent *redis.StringCmd
		flagged                            *redis.IntCmd
	}
	pipe := common.RDB.Pipeline()
	commands := make([]sampleCommands, 0, 30)
	for daysAgo := 1; daysAgo <= 30; daysAgo++ {
		day := now.AddDate(0, 0, -daysAgo).Format("20060102")
		dayKey := scopeKey + ":day:" + day
		commands = append(commands, sampleCommands{
			ips: pipe.SCard(ctx, dayKey+":ips"), agents: pipe.SCard(ctx, dayKey+":agents"), sessions: pipe.SCard(ctx, dayKey+":sessions"),
			requests: pipe.HGet(ctx, dayKey+":stats", "requests"), peakRate: pipe.HGet(ctx, dayKey+":stats", "peak_rate"),
			peakConcurrent: pipe.HGet(ctx, dayKey+":stats", "peak_concurrent"), flagged: pipe.Exists(ctx, distributionRiskFlaggedDayKey(scopeKey, day)),
		})
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return distributionRiskBaseline{}, err
	}
	samples := make([]distributionRiskSample, 0, 30)
	for _, item := range commands {
		flagged, err := item.flagged.Result()
		if err == nil && flagged > 0 {
			continue
		}
		sample := distributionRiskSample{
			IPs: int(item.ips.Val()), UserAgents: int(item.agents.Val()), Sessions: int(item.sessions.Val()),
		}
		sample.Requests, _ = strconv.Atoi(item.requests.Val())
		sample.PeakRate, _ = strconv.Atoi(item.peakRate.Val())
		sample.PeakConcurrent, _ = strconv.Atoi(item.peakConcurrent.Val())
		if sample.Requests > 0 {
			samples = append(samples, sample)
		}
	}
	baseline := distributionRiskBaseline{Days: len(samples)}
	for _, sample := range samples {
		baseline.Requests += sample.Requests
	}
	if len(samples) > 0 {
		baseline.P95IPs, baseline.P99IPs = distributionRiskPercentiles(samples, func(s distributionRiskSample) int { return s.IPs })
		baseline.P95UserAgents, baseline.P99UserAgents = distributionRiskPercentiles(samples, func(s distributionRiskSample) int { return s.UserAgents })
		baseline.P95Sessions, baseline.P99Sessions = distributionRiskPercentiles(samples, func(s distributionRiskSample) int { return s.Sessions })
		baseline.P95PeakRate, baseline.P99PeakRate = distributionRiskPercentiles(samples, func(s distributionRiskSample) int { return s.PeakRate })
		baseline.P95Concurrent, baseline.P99Concurrent = distributionRiskPercentiles(samples, func(s distributionRiskSample) int { return s.PeakConcurrent })
	}
	encoded, err := common.Marshal(baseline)
	if err != nil {
		return distributionRiskBaseline{}, err
	}
	if err := common.RDB.Set(ctx, cacheKey, encoded, 10*time.Minute).Err(); err != nil {
		return distributionRiskBaseline{}, err
	}
	return baseline, nil
}

func distributionRiskPercentiles(samples []distributionRiskSample, value func(distributionRiskSample) int) (int, int) {
	values := make([]int, 0, len(samples))
	for _, sample := range samples {
		values = append(values, value(sample))
	}
	sort.Ints(values)
	return values[max(0, int(math.Ceil(float64(len(values))*0.95))-1)], values[max(0, int(math.Ceil(float64(len(values))*0.99))-1)]
}
