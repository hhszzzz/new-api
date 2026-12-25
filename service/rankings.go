package service

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/singleflight"
)

const (
	rankingCacheTTL         = 5 * time.Minute
	rankingCacheMaxEntries  = 256
	rankingLeaderboardLimit = 20
	rankingHistoryLimit     = 10
	rankingVendorLimit      = 5
	rankingMoverLimit       = 6
	rankingUserLimit        = 20
	rankingOthersLabel      = "Others"
	rankingUnknownVendor    = "Unknown"
	rankingUnknownGroup     = "Unknown"
	rankingMaxCustomDays    = 366
)

const (
	RankingViewerAnonymous RankingViewer = "anonymous"
	RankingViewerUser      RankingViewer = "user"
	RankingViewerAdmin     RankingViewer = "admin"
)

type RankingViewer string

// RankingsRequest describes the dimensions that affect a rankings response.
// Timestamps are Unix seconds and are only required for the custom period.
type RankingsRequest struct {
	Period         string
	StartTimestamp *int64
	EndTimestamp   *int64
	VisibleModels  []string
	Viewer         RankingViewer
	// ViewerGroups carries the authenticated viewer's group memberships. For
	// RankingViewerUser all usage statistics are scoped to these groups so
	// users cannot read usage in groups they do not belong to. An empty list
	// permits no groups. Anonymous and admin viewers bypass the scoping.
	ViewerGroups []string
}

// RankingsOptions is kept as a descriptive alias for callers that build
// rankings queries outside the controller package.
type RankingsOptions = RankingsRequest

type RankingsResponse struct {
	Range              RankingRange       `json:"range"`
	TotalTokens        int64              `json:"total_tokens"`
	TotalQuota         int64              `json:"total_quota"`
	TotalUSD           float64            `json:"total_usd"`
	Models             []RankedModel      `json:"models"`
	Vendors            []RankedVendor     `json:"vendors"`
	TopMovers          []RankingMover     `json:"top_movers"`
	TopDroppers        []RankingMover     `json:"top_droppers"`
	ModelsHistory      ModelHistorySeries `json:"models_history"`
	VendorShareHistory VendorShareSeries  `json:"vendor_share_history"`
	UserUsage          *RankingUserUsage  `json:"user_usage,omitempty"`
}

type RankingRange struct {
	Period                 string `json:"period"`
	StartTimestamp         int64  `json:"start_timestamp"`
	EndTimestamp           int64  `json:"end_timestamp"`
	PreviousStartTimestamp int64  `json:"previous_start_timestamp"`
	PreviousEndTimestamp   int64  `json:"previous_end_timestamp"`
	Bucket                 string `json:"bucket"`
	BucketSeconds          int64  `json:"bucket_seconds"`
}

type RankedModel struct {
	Rank         int     `json:"rank"`
	PreviousRank *int    `json:"previous_rank,omitempty"`
	ModelName    string  `json:"model_name"`
	Vendor       string  `json:"vendor"`
	Icon         string  `json:"icon,omitempty"`
	VendorIcon   string  `json:"vendor_icon,omitempty"`
	Category     string  `json:"category"`
	TotalTokens  int64   `json:"total_tokens"`
	TotalQuota   int64   `json:"total_quota"`
	TotalUSD     float64 `json:"total_usd"`
	Share        float64 `json:"share"`
	QuotaShare   float64 `json:"quota_share"`
	GrowthPct    float64 `json:"growth_pct"`
}

type RankedVendor struct {
	Rank        int     `json:"rank"`
	Vendor      string  `json:"vendor"`
	VendorIcon  string  `json:"vendor_icon,omitempty"`
	TotalTokens int64   `json:"total_tokens"`
	TotalQuota  int64   `json:"total_quota"`
	TotalUSD    float64 `json:"total_usd"`
	Share       float64 `json:"share"`
	QuotaShare  float64 `json:"quota_share"`
	GrowthPct   float64 `json:"growth_pct"`
	ModelsCount int     `json:"models_count"`
	TopModel    string  `json:"top_model"`
}

type RankingMover struct {
	ModelName   string  `json:"model_name"`
	Vendor      string  `json:"vendor"`
	Icon        string  `json:"icon,omitempty"`
	VendorIcon  string  `json:"vendor_icon,omitempty"`
	RankDelta   int     `json:"rank_delta"`
	CurrentRank int     `json:"current_rank"`
	GrowthPct   float64 `json:"growth_pct"`
}

type ModelHistoryPoint struct {
	Ts     string  `json:"ts"`
	Label  string  `json:"label"`
	Model  string  `json:"model"`
	Vendor string  `json:"vendor"`
	Tokens int64   `json:"tokens"`
	Quota  int64   `json:"quota"`
	USD    float64 `json:"usd"`
}

type ModelHistoryModel struct {
	Name       string  `json:"name"`
	Vendor     string  `json:"vendor"`
	Total      int64   `json:"total"`
	TotalQuota int64   `json:"total_quota"`
	TotalUSD   float64 `json:"total_usd"`
}

type ModelHistorySeries struct {
	Points  []ModelHistoryPoint `json:"points"`
	Models  []ModelHistoryModel `json:"models"`
	Buckets int                 `json:"buckets"`
}

type VendorSharePoint struct {
	Ts         string  `json:"ts"`
	Label      string  `json:"label"`
	Vendor     string  `json:"vendor"`
	Share      float64 `json:"share"`
	QuotaShare float64 `json:"quota_share"`
	Tokens     int64   `json:"tokens"`
	Quota      int64   `json:"quota"`
	USD        float64 `json:"usd"`
}

type VendorShareVendor struct {
	Name       string  `json:"name"`
	Total      int64   `json:"total"`
	TotalQuota int64   `json:"total_quota"`
	TotalUSD   float64 `json:"total_usd"`
	Share      float64 `json:"share"`
	QuotaShare float64 `json:"quota_share"`
}

type VendorShareSeries struct {
	Points  []VendorSharePoint  `json:"points"`
	Vendors []VendorShareVendor `json:"vendors"`
	Buckets int                 `json:"buckets"`
}

type RankingUserUsage struct {
	TotalTokens int64         `json:"total_tokens"`
	TotalQuota  int64         `json:"total_quota"`
	TotalUSD    float64       `json:"total_usd"`
	Users       []RankingUser `json:"users"`
}

type RankingUser struct {
	Rank        int                `json:"rank"`
	Username    string             `json:"username"`
	TotalTokens int64              `json:"total_tokens"`
	TotalQuota  int64              `json:"total_quota"`
	TotalUSD    float64            `json:"total_usd"`
	QuotaShare  float64            `json:"quota_share"`
	TokenShare  float64            `json:"token_share"`
	Groups      []RankingUserGroup `json:"groups"`
	Models      []RankingUserModel `json:"models"`
}

type RankingUserModel struct {
	ModelName   string  `json:"model_name"`
	TotalTokens int64   `json:"total_tokens"`
	TotalQuota  int64   `json:"total_quota"`
	TotalUSD    float64 `json:"total_usd"`
	QuotaShare  float64 `json:"quota_share"`
	TokenShare  float64 `json:"token_share"`
}

type RankingUserGroup struct {
	UseGroup    string  `json:"use_group"`
	TotalTokens int64   `json:"total_tokens"`
	TotalQuota  int64   `json:"total_quota"`
	TotalUSD    float64 `json:"total_usd"`
	QuotaShare  float64 `json:"quota_share"`
	TokenShare  float64 `json:"token_share"`
}

type rankingPeriodConfig struct {
	id          string
	bucketSize  int64
	labelLayout string
	hasPrevious bool
	bucketName  string
	// calendar returns the start of the current calendar period in the
	// server's local timezone. Presets resolve against it so the range
	// matches what the UI labels (本周/本月/今年) promise, instead of a
	// rolling window ending now.
	calendar func(now time.Time) time.Time
}

type rankingResolvedRange struct {
	config        rankingPeriodConfig
	start         int64
	end           int64
	previousStart int64
	previousEnd   int64
	bucketAnchor  int64
}

type rankingCacheItem struct {
	expiresAt time.Time
	data      *RankingsResponse
}

type rankingModelMeta struct {
	vendor     string
	icon       string
	vendorIcon string
}

type vendorAggregate struct {
	name           string
	icon           string
	totalTokens    int64
	totalQuota     int64
	previousTokens int64
	models         map[string]struct{}
	topModel       string
	topModelTokens int64
}

type historyAggregate struct {
	tokens int64
	quota  int64
}

type rankingUserAggregate struct {
	key      string
	username string
	// visibleTokens/visibleQuota track only the rows that survived group
	// scoping, so a user is neither ranked nor sized by usage the viewer
	// cannot see.
	visibleTokens int64
	visibleQuota  int64
	groups        map[string]*historyAggregate
	models        map[string]*historyAggregate
}

var (
	rankingCacheMu     sync.Mutex
	rankingCache       = map[string]rankingCacheItem{}
	rankingCacheFlight singleflight.Group
)

// GetRankingsSnapshot preserves the original service entry point. New callers
// should use GetRankingsSnapshotWithOptions so the viewer level and custom
// timestamps are explicit.
func GetRankingsSnapshot(period string, visibleModelNames []string, canViewPrivate bool) (*RankingsResponse, error) {
	viewer := RankingViewerAnonymous
	if canViewPrivate {
		viewer = RankingViewerAdmin
	}
	return GetRankingsSnapshotWithOptions(RankingsRequest{
		Period:        period,
		VisibleModels: visibleModelNames,
		Viewer:        viewer,
	})
}
func GetRankingsSnapshotWithOptions(options RankingsRequest) (*RankingsResponse, error) {
	viewer := normalizeRankingViewer(options.Viewer)
	canViewPrivate := viewer == RankingViewerAdmin
	requestNow := time.Now()
	resolved, err := resolveRankingRange(
		options.Period,
		options.StartTimestamp,
		options.EndTimestamp,
		requestNow,
	)
	if err != nil {
		return nil, err
	}
	quotaPerUnit := common.GetQuotaPerUnit()
	visibleModelNames, visibilityCacheKey := rankingVisibilityCacheKey(options.VisibleModels, canViewPrivate)
	viewerGroups, groupsCacheKey := rankingViewerGroupsCacheKey(viewer, options.ViewerGroups)
	// Keep the response range current while sharing the cache entry for
	// requests within the same five-minute snapshot window.
	cacheRange, err := resolveRankingCacheRange(options, resolved, requestNow)
	if err != nil {
		return nil, err
	}
	cacheKey := fmt.Sprintf(
		"%s:%d:%d:%s:%s:%s:%x",
		cacheRange.config.id,
		cacheRange.start,
		cacheRange.end,
		viewer,
		visibilityCacheKey,
		groupsCacheKey,
		math.Float64bits(quotaPerUnit),
	)

	return loadRankingsSnapshot(cacheKey, func() (*RankingsResponse, error) {
		return buildRankingsSnapshot(resolved, visibleModelNames, canViewPrivate, viewer, viewerGroups, quotaPerUnit)
	})
}

// rankingViewerGroupsCacheKey canonicalizes the viewer's group memberships for
// the cache key. Anonymous and admin viewers never use the group scoping, so
// they share one entry regardless of the list passed in.
func loadRankingsSnapshot(cacheKey string, load func() (*RankingsResponse, error)) (*RankingsResponse, error) {
	if data := cachedRankingsSnapshot(cacheKey, time.Now()); data != nil {
		return data, nil
	}

	value, err, _ := rankingCacheFlight.Do(cacheKey, func() (any, error) {
		if data := cachedRankingsSnapshot(cacheKey, time.Now()); data != nil {
			return data, nil
		}
		data, loadErr := load()
		if loadErr != nil {
			return nil, loadErr
		}

		now := time.Now()
		rankingCacheMu.Lock()
		cleanRankingCacheLocked(now)
		rankingCache[cacheKey] = rankingCacheItem{
			expiresAt: now.Add(rankingCacheTTL),
			data:      data,
		}
		trimRankingCacheLocked()
		rankingCacheMu.Unlock()
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	data, ok := value.(*RankingsResponse)
	if !ok {
		return nil, fmt.Errorf("invalid rankings cache value")
	}
	return data, nil
}

func cachedRankingsSnapshot(cacheKey string, now time.Time) *RankingsResponse {
	rankingCacheMu.Lock()
	defer rankingCacheMu.Unlock()
	cleanRankingCacheLocked(now)
	if item, ok := rankingCache[cacheKey]; ok {
		return item.data
	}
	return nil
}

func cleanRankingCacheLocked(now time.Time) {
	for key, item := range rankingCache {
		if !now.Before(item.expiresAt) {
			delete(rankingCache, key)
		}
	}
}

func trimRankingCacheLocked() {
	for len(rankingCache) > rankingCacheMaxEntries {
		var oldestKey string
		var oldestExpiry time.Time
		for key, item := range rankingCache {
			if oldestKey == "" || item.expiresAt.Before(oldestExpiry) {
				oldestKey = key
				oldestExpiry = item.expiresAt
			}
		}
		delete(rankingCache, oldestKey)
	}
}

func InvalidateRankingsCache() {
	rankingCacheMu.Lock()
	rankingCache = map[string]rankingCacheItem{}
	rankingCacheMu.Unlock()
}
