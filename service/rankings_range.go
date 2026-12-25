package service

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"
)

func rankingViewerGroupsCacheKey(viewer RankingViewer, viewerGroups []string) ([]string, string) {
	if viewer != RankingViewerUser {
		return nil, "unscoped"
	}
	seen := make(map[string]struct{}, len(viewerGroups))
	canonical := make([]string, 0, len(viewerGroups))
	for _, groupName := range viewerGroups {
		groupName = strings.TrimSpace(groupName)
		if groupName == "" {
			continue
		}
		if _, ok := seen[groupName]; ok {
			continue
		}
		seen[groupName] = struct{}{}
		canonical = append(canonical, groupName)
	}
	sort.Strings(canonical)
	digest := sha256.Sum256([]byte(strings.Join(canonical, "\x00")))
	return canonical, fmt.Sprintf("groups:%x", digest)
}

func normalizeRankingViewer(viewer RankingViewer) RankingViewer {
	switch viewer {
	case RankingViewerAdmin, RankingViewerUser, RankingViewerAnonymous:
		return viewer
	default:
		// An omitted or unknown viewer must fail closed. In particular, callers
		// that provide a visibility list without an explicit auth level must not
		// receive the private user_usage block.
		return RankingViewerAnonymous
	}
}

// Preset and future-clamped ranges are resolved on the cache window boundary so
// their cache keys do not change every second.
func rankingCacheNow(now time.Time) time.Time {
	return now.Truncate(rankingCacheTTL)
}

func resolveRankingCacheRange(options RankingsRequest, resolved rankingResolvedRange, now time.Time) (rankingResolvedRange, error) {
	cacheNow := rankingCacheNow(now)
	if options.Period != "custom" {
		return resolveRankingRange(
			options.Period,
			options.StartTimestamp,
			options.EndTimestamp,
			cacheNow,
		)
	}

	cacheRange := resolved
	if options.EndTimestamp != nil && *options.EndTimestamp > now.Unix() {
		cacheRange.end = cacheNow.Unix()
		if cacheRange.end < cacheRange.start {
			// The requested start may fall inside the current cache window. The
			// actual range was already validated against `now`; clamp only the
			// cache key so a valid request is not rejected by the older boundary.
			cacheRange.end = cacheRange.start
		}
	}
	return cacheRange, nil
}

func rankingVisibilityCacheKey(modelNames []string, canViewPrivate bool) ([]string, string) {
	if canViewPrivate {
		return nil, "private"
	}
	seen := make(map[string]struct{}, len(modelNames))
	canonical := make([]string, 0, len(modelNames))
	for _, modelName := range modelNames {
		if modelName == "" {
			continue
		}
		if _, ok := seen[modelName]; ok {
			continue
		}
		seen[modelName] = struct{}{}
		canonical = append(canonical, modelName)
	}
	sort.Strings(canonical)
	digest := sha256.Sum256([]byte(strings.Join(canonical, "\x00")))
	return canonical, fmt.Sprintf("visible:%x", digest)
}

func rankingConfig(period string) (rankingPeriodConfig, error) {
	switch period {
	case "", "week":
		return rankingPeriodConfig{id: "week", calendar: rankingCalendarWeekStart, bucketSize: 24 * 3600, labelLayout: "Jan 2", hasPrevious: true, bucketName: "day"}, nil
	case "today":
		return rankingPeriodConfig{id: "today", calendar: rankingCalendarDayStart, bucketSize: 3600, labelLayout: "15:04", hasPrevious: true, bucketName: "hour"}, nil
	case "month":
		return rankingPeriodConfig{id: "month", calendar: rankingCalendarMonthStart, bucketSize: 24 * 3600, labelLayout: "Jan 2", hasPrevious: true, bucketName: "day"}, nil
	case "year":
		return rankingPeriodConfig{id: "year", calendar: rankingCalendarYearStart, bucketSize: 7 * 24 * 3600, labelLayout: "Jan 2", hasPrevious: true, bucketName: "week"}, nil
	default:
		return rankingPeriodConfig{}, fmt.Errorf("invalid ranking period: %s", period)
	}
}

func rankingCalendarDayStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func rankingCalendarWeekStart(now time.Time) time.Time {
	// Weeks start on Monday, matching the labels the UI shows for the period.
	daysSinceMonday := (int(now.Weekday()) + 6) % 7
	return rankingCalendarDayStart(now).AddDate(0, 0, -daysSinceMonday)
}

func rankingCalendarMonthStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

func rankingCalendarYearStart(now time.Time) time.Time {
	return time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
}

func resolveRankingRange(period string, startTimestamp *int64, endTimestamp *int64, now time.Time) (rankingResolvedRange, error) {
	if period == "" {
		period = "week"
	}
	config, err := rankingConfig(period)
	if err == nil {
		end := now.Unix()
		start := config.calendar(now).Unix()
		resolved := makeResolvedRankingRange(config, start, end)
		resolved.bucketAnchor = start
		return resolved, nil
	}
	if period != "custom" {
		return rankingResolvedRange{}, err
	}
	if startTimestamp == nil || endTimestamp == nil {
		return rankingResolvedRange{}, fmt.Errorf("custom ranking period requires start_timestamp and end_timestamp")
	}
	start := *startTimestamp
	end := *endTimestamp
	if start <= 0 || end <= 0 {
		return rankingResolvedRange{}, fmt.Errorf("ranking timestamps must be positive")
	}
	if end > now.Unix() {
		end = now.Unix()
	}
	if end < start {
		return rankingResolvedRange{}, fmt.Errorf("ranking start_timestamp must not be after end_timestamp")
	}
	maxSeconds := int64(rankingMaxCustomDays) * 24 * 60 * 60
	if end-start+1 > maxSeconds {
		return rankingResolvedRange{}, fmt.Errorf("custom ranking period cannot exceed %d days", rankingMaxCustomDays)
	}

	duration := time.Duration(end-start+1) * time.Second
	config = rankingPeriodConfig{
		id:          "custom",
		hasPrevious: true,
	}
	switch {
	case duration <= 48*time.Hour:
		config.bucketSize = 3600
		config.labelLayout = "Jan 2 15:04"
		config.bucketName = "hour"
	case duration <= 60*24*time.Hour:
		config.bucketSize = 24 * 3600
		config.labelLayout = "Jan 2"
		config.bucketName = "day"
	default:
		config.bucketSize = 7 * 24 * 3600
		config.labelLayout = "Jan 2"
		config.bucketName = "week"
	}
	resolved := makeResolvedRankingRange(config, start, end)
	resolved.bucketAnchor = start
	return resolved, nil
}

func makeResolvedRankingRange(config rankingPeriodConfig, start int64, end int64) rankingResolvedRange {
	span := end - start + 1
	previousEnd := start - 1
	previousStart := previousEnd - span + 1
	return rankingResolvedRange{
		config:        config,
		start:         start,
		end:           end,
		previousStart: previousStart,
		previousEnd:   previousEnd,
	}
}
