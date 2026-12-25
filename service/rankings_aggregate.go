package service

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
)

func buildRankingsSnapshot(resolved rankingResolvedRange, visibleModelNames []string, canViewPrivate bool, viewer RankingViewer, viewerGroups []string, quotaPerUnit float64) (*RankingsResponse, error) {
	currentTotals, err := model.GetRankingQuotaTotals(resolved.start, resolved.end, visibleModelNames, canViewPrivate, viewerGroups)
	if err != nil {
		return nil, err
	}
	currentBuckets, err := model.GetRankingQuotaBuckets(resolved.start, resolved.end, resolved.config.bucketSize, resolved.bucketAnchor, visibleModelNames, canViewPrivate, viewerGroups)
	if err != nil {
		return nil, err
	}

	var previousTotals []model.RankingQuotaTotal
	if resolved.config.hasPrevious {
		previousTotals, err = model.GetRankingQuotaTotals(resolved.previousStart, resolved.previousEnd, visibleModelNames, canViewPrivate, viewerGroups)
		if err != nil {
			return nil, err
		}
	}
	currentTotals = normalizeRedactedRankingTotals(currentTotals)
	currentBuckets = normalizeRedactedRankingBuckets(currentBuckets)
	previousTotals = normalizeRedactedRankingTotals(previousTotals)

	meta := buildRankingModelMeta()
	meta[rankingOthersLabel] = rankingModelMeta{vendor: "Various"}
	totalTokens := sumRankingTokens(currentTotals)
	totalQuota := sumRankingQuota(currentTotals)
	previousRankByModel := rankingRankMap(previousTotals)
	previousTokensByModel := rankingTokenMap(previousTotals)

	rankedModels := buildRankedModels(currentTotals, totalTokens, totalQuota, previousRankByModel, previousTokensByModel, meta, resolved.config.hasPrevious, quotaPerUnit)
	vendors := buildRankedVendors(currentTotals, previousTotals, totalTokens, totalQuota, meta, resolved.config.hasPrevious, quotaPerUnit)
	modelHistory := buildModelHistory(currentBuckets, currentTotals, meta, resolved.config, quotaPerUnit)
	vendorHistory := buildVendorShareHistory(currentBuckets, vendors, totalTokens, totalQuota, meta, resolved.config, quotaPerUnit)
	movers, droppers := buildRankingMovers(rankedModels)

	response := &RankingsResponse{
		Range: RankingRange{
			Period:                 resolved.config.id,
			StartTimestamp:         resolved.start,
			EndTimestamp:           resolved.end,
			PreviousStartTimestamp: resolved.previousStart,
			PreviousEndTimestamp:   resolved.previousEnd,
			Bucket:                 resolved.config.bucketName,
			BucketSeconds:          resolved.config.bucketSize,
		},
		TotalTokens:        totalTokens,
		TotalQuota:         totalQuota,
		TotalUSD:           rankingQuotaUSD(totalQuota, quotaPerUnit),
		Models:             limitRankedModels(rankedModels, rankingLeaderboardLimit),
		Vendors:            vendors,
		TopMovers:          movers,
		TopDroppers:        droppers,
		ModelsHistory:      modelHistory,
		VendorShareHistory: vendorHistory,
	}
	if viewer != RankingViewerAnonymous {
		userRows, queryErr := model.GetRankingUserQuotaTotals(resolved.start, resolved.end, visibleModelNames, canViewPrivate, viewerGroups)
		if queryErr != nil {
			return nil, queryErr
		}
		response.UserUsage = buildRankingUserUsage(userRows, totalTokens, totalQuota, canViewPrivate, viewerGroups, quotaPerUnit)
	}
	return response, nil
}

func buildRankingModelMeta() map[string]rankingModelMeta {
	vendorByID := make(map[int]model.PricingVendor)
	for _, vendor := range model.GetVendors() {
		vendorByID[vendor.ID] = vendor
	}

	meta := make(map[string]rankingModelMeta)
	for _, pricing := range model.GetPricing() {
		item := rankingModelMeta{vendor: rankingUnknownVendor, icon: pricing.Icon}
		if vendor, ok := vendorByID[pricing.VendorID]; ok {
			item.vendor = vendor.Name
			item.vendorIcon = vendor.Icon
		} else if pricing.OwnerBy != "" {
			item.vendor = pricing.OwnerBy
		}
		meta[pricing.ModelName] = item
	}
	return meta
}

func modelMeta(modelName string, meta map[string]rankingModelMeta) rankingModelMeta {
	if item, ok := meta[modelName]; ok && item.vendor != "" {
		return item
	}
	return rankingModelMeta{vendor: rankingUnknownVendor}
}

func normalizeRedactedRankingTotals(rows []model.RankingQuotaTotal) []model.RankingQuotaTotal {
	totals := make(map[string]*model.RankingQuotaTotal, len(rows))
	for _, row := range rows {
		modelName := row.ModelName
		if modelName == "" {
			modelName = rankingOthersLabel
		}
		aggregate, ok := totals[modelName]
		if !ok {
			aggregate = &model.RankingQuotaTotal{ModelName: modelName}
			totals[modelName] = aggregate
		}
		aggregate.TotalTokens += row.TotalTokens
		aggregate.TotalQuota += row.TotalQuota
	}
	result := make([]model.RankingQuotaTotal, 0, len(totals))
	for _, aggregate := range totals {
		result = append(result, *aggregate)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].TotalTokens != result[j].TotalTokens {
			return result[i].TotalTokens > result[j].TotalTokens
		}
		if result[i].TotalQuota != result[j].TotalQuota {
			return result[i].TotalQuota > result[j].TotalQuota
		}
		return result[i].ModelName < result[j].ModelName
	})
	return result
}

func normalizeRedactedRankingBuckets(rows []model.RankingQuotaBucket) []model.RankingQuotaBucket {
	type aggregateKey struct {
		modelName string
		bucket    int64
	}
	totals := make(map[aggregateKey]*model.RankingQuotaBucket, len(rows))
	for _, row := range rows {
		modelName := row.ModelName
		if modelName == "" {
			modelName = rankingOthersLabel
		}
		key := aggregateKey{modelName: modelName, bucket: row.Bucket}
		aggregate, ok := totals[key]
		if !ok {
			aggregate = &model.RankingQuotaBucket{ModelName: modelName, Bucket: row.Bucket}
			totals[key] = aggregate
		}
		aggregate.Tokens += row.Tokens
		aggregate.Quota += row.Quota
	}
	result := make([]model.RankingQuotaBucket, 0, len(totals))
	for _, aggregate := range totals {
		result = append(result, *aggregate)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Bucket != result[j].Bucket {
			return result[i].Bucket < result[j].Bucket
		}
		return result[i].ModelName < result[j].ModelName
	})
	return result
}

func buildRankedModels(totals []model.RankingQuotaTotal, totalTokens int64, totalQuota int64, previousRanks map[string]int, previousTokens map[string]int64, meta map[string]rankingModelMeta, showGrowth bool, quotaPerUnit float64) []RankedModel {
	rows := make([]RankedModel, 0, len(totals))
	for idx, item := range totals {
		modelMeta := modelMeta(item.ModelName, meta)
		var previousRank *int
		if rank, ok := previousRanks[item.ModelName]; ok {
			rankCopy := rank
			previousRank = &rankCopy
		}
		growth := 0.0
		if showGrowth {
			growth = rankingGrowthPct(item.TotalTokens, previousTokens[item.ModelName])
		}
		rows = append(rows, RankedModel{
			Rank:         idx + 1,
			PreviousRank: previousRank,
			ModelName:    item.ModelName,
			Vendor:       modelMeta.vendor,
			Icon:         modelMeta.icon,
			VendorIcon:   modelMeta.vendorIcon,
			Category:     "all",
			TotalTokens:  item.TotalTokens,
			TotalQuota:   item.TotalQuota,
			TotalUSD:     rankingQuotaUSD(item.TotalQuota, quotaPerUnit),
			Share:        rankingShare(item.TotalTokens, totalTokens),
			QuotaShare:   rankingShare(item.TotalQuota, totalQuota),
			GrowthPct:    growth,
		})
	}
	return rows
}

func buildRankedVendors(currentTotals []model.RankingQuotaTotal, previousTotals []model.RankingQuotaTotal, totalTokens int64, totalQuota int64, meta map[string]rankingModelMeta, showGrowth bool, quotaPerUnit float64) []RankedVendor {
	aggregates := make(map[string]*vendorAggregate)
	for _, item := range currentTotals {
		modelMeta := modelMeta(item.ModelName, meta)
		agg := ensureVendorAggregate(aggregates, modelMeta)
		agg.totalTokens += item.TotalTokens
		agg.totalQuota += item.TotalQuota
		agg.models[item.ModelName] = struct{}{}
		if item.TotalTokens > agg.topModelTokens {
			agg.topModel = item.ModelName
			agg.topModelTokens = item.TotalTokens
		}
	}
	for _, item := range previousTotals {
		modelMeta := modelMeta(item.ModelName, meta)
		agg := ensureVendorAggregate(aggregates, modelMeta)
		agg.previousTokens += item.TotalTokens
	}

	rows := make([]RankedVendor, 0, len(aggregates))
	for _, agg := range aggregates {
		if agg.totalTokens <= 0 && agg.totalQuota <= 0 {
			continue
		}
		growth := 0.0
		if showGrowth {
			growth = rankingGrowthPct(agg.totalTokens, agg.previousTokens)
		}
		rows = append(rows, RankedVendor{
			Vendor:      agg.name,
			VendorIcon:  agg.icon,
			TotalTokens: agg.totalTokens,
			TotalQuota:  agg.totalQuota,
			TotalUSD:    rankingQuotaUSD(agg.totalQuota, quotaPerUnit),
			Share:       rankingShare(agg.totalTokens, totalTokens),
			QuotaShare:  rankingShare(agg.totalQuota, totalQuota),
			GrowthPct:   growth,
			ModelsCount: len(agg.models),
			TopModel:    agg.topModel,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TotalTokens != rows[j].TotalTokens {
			return rows[i].TotalTokens > rows[j].TotalTokens
		}
		if rows[i].TotalQuota != rows[j].TotalQuota {
			return rows[i].TotalQuota > rows[j].TotalQuota
		}
		return rows[i].Vendor < rows[j].Vendor
	})
	for idx := range rows {
		rows[idx].Rank = idx + 1
	}
	return rows
}

func ensureVendorAggregate(aggregates map[string]*vendorAggregate, meta rankingModelMeta) *vendorAggregate {
	name := meta.vendor
	if name == "" {
		name = rankingUnknownVendor
	}
	agg, ok := aggregates[name]
	if !ok {
		agg = &vendorAggregate{
			name:   name,
			icon:   meta.vendorIcon,
			models: make(map[string]struct{}),
		}
		aggregates[name] = agg
	}
	if agg.icon == "" && meta.vendorIcon != "" {
		agg.icon = meta.vendorIcon
	}
	return agg
}

func buildModelHistory(buckets []model.RankingQuotaBucket, totals []model.RankingQuotaTotal, meta map[string]rankingModelMeta, config rankingPeriodConfig, quotaPerUnit float64) ModelHistorySeries {
	topModels := make(map[string]struct{})
	models := make([]ModelHistoryModel, 0, minInt(len(totals), rankingHistoryLimit)+1)
	otherTotal := historyAggregate{}
	for idx, item := range totals {
		if idx < rankingHistoryLimit {
			topModels[item.ModelName] = struct{}{}
			modelMeta := modelMeta(item.ModelName, meta)
			models = append(models, ModelHistoryModel{
				Name:       item.ModelName,
				Vendor:     modelMeta.vendor,
				Total:      item.TotalTokens,
				TotalQuota: item.TotalQuota,
				TotalUSD:   rankingQuotaUSD(item.TotalQuota, quotaPerUnit),
			})
			continue
		}
		otherTotal.tokens += item.TotalTokens
		otherTotal.quota += item.TotalQuota
	}
	if otherTotal.tokens > 0 || otherTotal.quota > 0 {
		if _, alreadyVisible := topModels[rankingOthersLabel]; alreadyVisible {
			for i := range models {
				if models[i].Name == rankingOthersLabel {
					models[i].Total += otherTotal.tokens
					models[i].TotalQuota += otherTotal.quota
					models[i].TotalUSD = rankingQuotaUSD(models[i].TotalQuota, quotaPerUnit)
					break
				}
			}
		} else {
			models = append(models, ModelHistoryModel{Name: rankingOthersLabel, Vendor: "Various", Total: otherTotal.tokens, TotalQuota: otherTotal.quota, TotalUSD: rankingQuotaUSD(otherTotal.quota, quotaPerUnit)})
		}
	}

	bucketSet := make(map[int64]struct{})
	totalsByBucketAndModel := make(map[int64]map[string]historyAggregate)
	for _, item := range buckets {
		modelName := item.ModelName
		if _, ok := topModels[modelName]; !ok {
			modelName = rankingOthersLabel
		}
		bucketSet[item.Bucket] = struct{}{}
		if _, ok := totalsByBucketAndModel[item.Bucket]; !ok {
			totalsByBucketAndModel[item.Bucket] = make(map[string]historyAggregate)
		}
		agg := totalsByBucketAndModel[item.Bucket][modelName]
		agg.tokens += item.Tokens
		agg.quota += item.Quota
		totalsByBucketAndModel[item.Bucket][modelName] = agg
	}

	sortedBuckets := sortedRankingBuckets(bucketSet)
	points := make([]ModelHistoryPoint, 0, len(sortedBuckets)*len(models))
	for _, bucket := range sortedBuckets {
		for _, historyModel := range models {
			agg := totalsByBucketAndModel[bucket][historyModel.Name]
			if agg.tokens <= 0 && agg.quota <= 0 {
				continue
			}
			points = append(points, ModelHistoryPoint{
				Ts:     rankingBucketTs(bucket),
				Label:  rankingBucketLabel(bucket, config),
				Model:  historyModel.Name,
				Vendor: historyModel.Vendor,
				Tokens: agg.tokens,
				Quota:  agg.quota,
				USD:    rankingQuotaUSD(agg.quota, quotaPerUnit),
			})
		}
	}

	return ModelHistorySeries{Points: points, Models: models, Buckets: len(sortedBuckets)}
}

func buildVendorShareHistory(buckets []model.RankingQuotaBucket, vendors []RankedVendor, totalTokens int64, totalQuota int64, meta map[string]rankingModelMeta, config rankingPeriodConfig, quotaPerUnit float64) VendorShareSeries {
	topVendors := make(map[string]struct{})
	vendorRows := make([]VendorShareVendor, 0, minInt(len(vendors), rankingVendorLimit)+1)
	otherTotal := historyAggregate{}
	for idx, vendor := range vendors {
		if idx < rankingVendorLimit {
			topVendors[vendor.Vendor] = struct{}{}
			vendorRows = append(vendorRows, VendorShareVendor{Name: vendor.Vendor, Total: vendor.TotalTokens, TotalQuota: vendor.TotalQuota, TotalUSD: vendor.TotalUSD, Share: vendor.Share, QuotaShare: vendor.QuotaShare})
			continue
		}
		otherTotal.tokens += vendor.TotalTokens
		otherTotal.quota += vendor.TotalQuota
	}
	if otherTotal.tokens > 0 || otherTotal.quota > 0 {
		vendorRows = append(vendorRows, VendorShareVendor{Name: rankingOthersLabel, Total: otherTotal.tokens, TotalQuota: otherTotal.quota, TotalUSD: rankingQuotaUSD(otherTotal.quota, quotaPerUnit), Share: rankingShare(otherTotal.tokens, totalTokens), QuotaShare: rankingShare(otherTotal.quota, totalQuota)})
	}

	bucketSet := make(map[int64]struct{})
	totalsByBucketAndVendor := make(map[int64]map[string]historyAggregate)
	totalsByBucket := make(map[int64]historyAggregate)
	for _, item := range buckets {
		modelMeta := modelMeta(item.ModelName, meta)
		vendorName := modelMeta.vendor
		if _, ok := topVendors[vendorName]; !ok {
			vendorName = rankingOthersLabel
		}
		bucketSet[item.Bucket] = struct{}{}
		if _, ok := totalsByBucketAndVendor[item.Bucket]; !ok {
			totalsByBucketAndVendor[item.Bucket] = make(map[string]historyAggregate)
		}
		agg := totalsByBucketAndVendor[item.Bucket][vendorName]
		agg.tokens += item.Tokens
		agg.quota += item.Quota
		totalsByBucketAndVendor[item.Bucket][vendorName] = agg
		bucketTotal := totalsByBucket[item.Bucket]
		bucketTotal.tokens += item.Tokens
		bucketTotal.quota += item.Quota
		totalsByBucket[item.Bucket] = bucketTotal
	}

	sortedBuckets := sortedRankingBuckets(bucketSet)
	points := make([]VendorSharePoint, 0, len(sortedBuckets)*len(vendorRows))
	for _, bucket := range sortedBuckets {
		for _, vendor := range vendorRows {
			agg := totalsByBucketAndVendor[bucket][vendor.Name]
			if agg.tokens <= 0 && agg.quota <= 0 {
				continue
			}
			bucketTotal := totalsByBucket[bucket]
			points = append(points, VendorSharePoint{
				Ts:         rankingBucketTs(bucket),
				Label:      rankingBucketLabel(bucket, config),
				Vendor:     vendor.Name,
				Share:      rankingShare(agg.tokens, bucketTotal.tokens),
				QuotaShare: rankingShare(agg.quota, bucketTotal.quota),
				Tokens:     agg.tokens,
				Quota:      agg.quota,
				USD:        rankingQuotaUSD(agg.quota, quotaPerUnit),
			})
		}
	}

	return VendorShareSeries{Points: points, Vendors: vendorRows, Buckets: len(sortedBuckets)}
}

// rankingViewerGroupSet normalizes the viewer's group memberships for the
// per-user group breakdown. Admins (canViewPrivate) keep every group; nil
// memberships mean "no scoping" only for admins, and a non-admin with no
// memberships is scoped to the empty set (nothing is visible).
func rankingViewerGroupSet(canViewPrivate bool, viewerGroups []string) map[string]struct{} {
	if canViewPrivate {
		return nil
	}
	allowed := make(map[string]struct{}, len(viewerGroups))
	for _, groupName := range viewerGroups {
		groupName = strings.TrimSpace(groupName)
		if groupName != "" {
			allowed[groupName] = struct{}{}
		}
	}
	return allowed
}

func buildRankingUserUsage(rows []model.RankingUserQuotaRow, totalTokens int64, totalQuota int64, canViewPrivate bool, viewerGroups []string, quotaPerUnit float64) *RankingUserUsage {
	allowedGroups := rankingViewerGroupSet(canViewPrivate, viewerGroups)
	aggregates := make(map[string]*rankingUserAggregate)
	var hiddenTokens, hiddenQuota int64
	for _, row := range rows {
		if row.HideFromRankings {
			hiddenTokens += row.TotalTokens
			hiddenQuota += row.TotalQuota
			continue
		}
		rawUsername := strings.TrimSpace(row.Username)
		if rawUsername == "" {
			continue
		}
		key := fmt.Sprintf("name\x00%s", rawUsername)
		if row.UserID > 0 {
			// Usernames can change between exports; a positive user ID is the
			// stable identity for aggregation. Legacy rows without an ID fall
			// back to the recorded username.
			key = fmt.Sprintf("user\x00%d", row.UserID)
		}
		username := rawUsername
		aggregate, ok := aggregates[key]
		if !ok {
			aggregate = &rankingUserAggregate{
				key:      key,
				username: username,
				groups:   make(map[string]*historyAggregate),
				models:   make(map[string]*historyAggregate),
			}
			aggregates[key] = aggregate
		} else if username < aggregate.username {
			// Keep the display name deterministic when historical rows retain a
			// stale username.
			aggregate.username = username
		}
		groupName := strings.TrimSpace(row.UseGroup)
		if groupName == "" {
			groupName = rankingUnknownGroup
		}
		if _, allowed := allowedGroups[groupName]; allowedGroups != nil && !allowed {
			// Viewers without membership in this group cannot read other users'
			// usage inside it; drop the row instead of leaking a bucket.
			continue
		}
		group, ok := aggregate.groups[groupName]
		if !ok {
			group = &historyAggregate{}
			aggregate.groups[groupName] = group
		}
		group.tokens += row.TotalTokens
		group.quota += row.TotalQuota
		aggregate.visibleTokens += row.TotalTokens
		aggregate.visibleQuota += row.TotalQuota
		modelName := strings.TrimSpace(row.ModelName)
		if modelName == "" {
			// Redacted model names fold into the same "Others" bucket the main
			// leaderboard uses.
			modelName = rankingOthersLabel
		}
		model, ok := aggregate.models[modelName]
		if !ok {
			model = &historyAggregate{}
			aggregate.models[modelName] = model
		}
		model.tokens += row.TotalTokens
		model.quota += row.TotalQuota
	}

	aggregateRows := make([]*rankingUserAggregate, 0, len(aggregates))
	for _, aggregate := range aggregates {
		if allowedGroups != nil && aggregate.visibleQuota <= 0 && aggregate.visibleTokens <= 0 {
			// Every row of this user fell outside the viewer's groups; the user
			// is invisible to this viewer entirely.
			continue
		}
		aggregateRows = append(aggregateRows, aggregate)
	}
	rankingTotalTokens, rankingTotalQuota := totalTokens, totalQuota
	if allowedGroups != nil {
		// Shares and section totals use the same scoped rows. Returning global
		// totals here would leak usage from groups the viewer cannot inspect.
		rankingTotalTokens = sumVisibleRankingTokens(aggregateRows)
		rankingTotalQuota = sumVisibleRankingQuota(aggregateRows)
	} else {
		// User opt-outs must be reflected in the section totals as well as the
		// rows, so their usage cannot be inferred from the difference.
		rankingTotalTokens = max(rankingTotalTokens-hiddenTokens, 0)
		rankingTotalQuota = max(rankingTotalQuota-hiddenQuota, 0)
	}
	usage := &RankingUserUsage{
		TotalTokens: rankingTotalTokens,
		TotalQuota:  rankingTotalQuota,
		TotalUSD:    rankingQuotaUSD(rankingTotalQuota, quotaPerUnit),
		Users:       make([]RankingUser, 0, minInt(len(aggregateRows), rankingUserLimit)),
	}
	sort.Slice(aggregateRows, func(i, j int) bool {
		if aggregateRows[i].visibleQuota != aggregateRows[j].visibleQuota {
			return aggregateRows[i].visibleQuota > aggregateRows[j].visibleQuota
		}
		if aggregateRows[i].visibleTokens != aggregateRows[j].visibleTokens {
			return aggregateRows[i].visibleTokens > aggregateRows[j].visibleTokens
		}
		if aggregateRows[i].username != aggregateRows[j].username {
			return aggregateRows[i].username < aggregateRows[j].username
		}
		return aggregateRows[i].key < aggregateRows[j].key
	})
	usedUsernames := make(map[string]struct{}, len(aggregateRows))
	for idx, aggregate := range aggregateRows {
		if idx >= rankingUserLimit {
			break
		}
		displayUsername := aggregate.username
		if !canViewPrivate {
			displayUsername = maskRankingUsername(displayUsername)
		}
		baseDisplayUsername := displayUsername
		for suffix := 2; ; suffix++ {
			if _, exists := usedUsernames[displayUsername]; !exists {
				usedUsernames[displayUsername] = struct{}{}
				break
			}
			displayUsername = fmt.Sprintf("%s (%d)", baseDisplayUsername, suffix)
		}
		user := RankingUser{
			Rank:        idx + 1,
			Username:    displayUsername,
			TotalTokens: aggregate.visibleTokens,
			TotalQuota:  aggregate.visibleQuota,
			TotalUSD:    rankingQuotaUSD(aggregate.visibleQuota, quotaPerUnit),
			QuotaShare:  rankingShare(aggregate.visibleQuota, rankingTotalQuota),
			TokenShare:  rankingShare(aggregate.visibleTokens, rankingTotalTokens),
			Groups:      make([]RankingUserGroup, 0, len(aggregate.groups)),
			Models:      make([]RankingUserModel, 0, len(aggregate.models)),
		}
		groupNames := make([]string, 0, len(aggregate.groups))
		for name := range aggregate.groups {
			groupNames = append(groupNames, name)
		}
		sort.Slice(groupNames, func(i, j int) bool {
			left := aggregate.groups[groupNames[i]]
			right := aggregate.groups[groupNames[j]]
			if left.quota != right.quota {
				return left.quota > right.quota
			}
			if left.tokens != right.tokens {
				return left.tokens > right.tokens
			}
			return groupNames[i] < groupNames[j]
		})
		for _, groupName := range groupNames {
			group := aggregate.groups[groupName]
			user.Groups = append(user.Groups, RankingUserGroup{
				UseGroup:    groupName,
				TotalTokens: group.tokens,
				TotalQuota:  group.quota,
				TotalUSD:    rankingQuotaUSD(group.quota, quotaPerUnit),
				QuotaShare:  rankingShare(group.quota, aggregate.visibleQuota),
				TokenShare:  rankingShare(group.tokens, aggregate.visibleTokens),
			})
		}
		modelNames := make([]string, 0, len(aggregate.models))
		for name := range aggregate.models {
			modelNames = append(modelNames, name)
		}
		sort.Slice(modelNames, func(i, j int) bool {
			left := aggregate.models[modelNames[i]]
			right := aggregate.models[modelNames[j]]
			if left.quota != right.quota {
				return left.quota > right.quota
			}
			if left.tokens != right.tokens {
				return left.tokens > right.tokens
			}
			return modelNames[i] < modelNames[j]
		})
		for _, modelName := range modelNames {
			model := aggregate.models[modelName]
			user.Models = append(user.Models, RankingUserModel{
				ModelName:   modelName,
				TotalTokens: model.tokens,
				TotalQuota:  model.quota,
				TotalUSD:    rankingQuotaUSD(model.quota, quotaPerUnit),
				QuotaShare:  rankingShare(model.quota, aggregate.visibleQuota),
				TokenShare:  rankingShare(model.tokens, aggregate.visibleTokens),
			})
		}
		usage.Users = append(usage.Users, user)
	}
	return usage
}

func maskRankingUsername(username string) string {
	runes := []rune(strings.TrimSpace(username))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) == 1 {
		return "***"
	}
	if len(runes) == 2 {
		return string(runes[0]) + "***"
	}
	return string(runes[0]) + "***" + string(runes[len(runes)-1])
}

func buildRankingMovers(models []RankedModel) ([]RankingMover, []RankingMover) {
	movers := make([]RankingMover, 0)
	droppers := make([]RankingMover, 0)
	for _, item := range models {
		if item.PreviousRank == nil {
			continue
		}
		delta := *item.PreviousRank - item.Rank
		if delta == 0 {
			continue
		}
		row := RankingMover{ModelName: item.ModelName, Vendor: item.Vendor, Icon: item.Icon, VendorIcon: item.VendorIcon, RankDelta: delta, CurrentRank: item.Rank, GrowthPct: item.GrowthPct}
		if delta > 0 {
			movers = append(movers, row)
		} else {
			droppers = append(droppers, row)
		}
	}
	sort.Slice(movers, func(i, j int) bool {
		if movers[i].RankDelta == movers[j].RankDelta {
			return movers[i].GrowthPct > movers[j].GrowthPct
		}
		return movers[i].RankDelta > movers[j].RankDelta
	})
	sort.Slice(droppers, func(i, j int) bool {
		if droppers[i].RankDelta == droppers[j].RankDelta {
			return droppers[i].GrowthPct < droppers[j].GrowthPct
		}
		return droppers[i].RankDelta < droppers[j].RankDelta
	})
	return limitRankingMovers(movers, rankingMoverLimit), limitRankingMovers(droppers, rankingMoverLimit)
}

func sortedRankingBuckets(bucketSet map[int64]struct{}) []int64 {
	buckets := make([]int64, 0, len(bucketSet))
	for bucket := range bucketSet {
		buckets = append(buckets, bucket)
	}
	slices.Sort(buckets)
	return buckets
}

func rankingBucketTs(bucket int64) string {
	return time.Unix(bucket, 0).UTC().Format(time.RFC3339)
}

func rankingBucketLabel(bucket int64, config rankingPeriodConfig) string {
	return time.Unix(bucket, 0).UTC().Format(config.labelLayout)
}

func rankingRankMap(totals []model.RankingQuotaTotal) map[string]int {
	ranks := make(map[string]int, len(totals))
	for idx, item := range totals {
		ranks[item.ModelName] = idx + 1
	}
	return ranks
}

func rankingTokenMap(totals []model.RankingQuotaTotal) map[string]int64 {
	tokens := make(map[string]int64, len(totals))
	for _, item := range totals {
		tokens[item.ModelName] = item.TotalTokens
	}
	return tokens
}

func sumRankingTokens(totals []model.RankingQuotaTotal) int64 {
	total := int64(0)
	for _, item := range totals {
		total += item.TotalTokens
	}
	return total
}

func sumRankingQuota(totals []model.RankingQuotaTotal) int64 {
	total := int64(0)
	for _, item := range totals {
		total += item.TotalQuota
	}
	return total
}

func sumVisibleRankingTokens(rows []*rankingUserAggregate) int64 {
	total := int64(0)
	for _, row := range rows {
		total += row.visibleTokens
	}
	return total
}

func sumVisibleRankingQuota(rows []*rankingUserAggregate) int64 {
	total := int64(0)
	for _, row := range rows {
		total += row.visibleQuota
	}
	return total
}

func rankingShare(value int64, total int64) float64 {
	if total <= 0 || value <= 0 {
		return 0
	}
	return roundRankingFloat(float64(value) / float64(total))
}

func rankingGrowthPct(current int64, previous int64) float64 {
	if previous <= 0 {
		if current > 0 {
			return 100
		}
		return 0
	}
	return roundRankingFloat((float64(current-previous) / float64(previous)) * 100)
}

func rankingQuotaUSD(quota int64, quotaPerUnit float64) float64 {
	if quotaPerUnit <= 0 || math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) {
		return 0
	}
	return float64(quota) / quotaPerUnit
}

func roundRankingFloat(value float64) float64 {
	return math.Round(value*10000) / 10000
}

func limitRankedModels(rows []RankedModel, limit int) []RankedModel {
	if limit <= 0 || len(rows) <= limit {
		return rows
	}
	return rows[:limit]
}

func limitRankingMovers(rows []RankingMover, limit int) []RankingMover {
	if limit <= 0 || len(rows) <= limit {
		return rows
	}
	return rows[:limit]
}

func minInt(a int, b int) int {
	if a < b {
		return a
	}
	return b
}
