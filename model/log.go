package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

type LogSortOptions struct {
	SortBy    string
	SortOrder string
}

type LogFilter struct {
	Type                int
	StartTimestamp      int64
	EndTimestamp        int64
	ModelName           string
	Username            string
	TokenName           string
	Channel             int
	AggregateId         int
	Group               string
	RequestId           string
	UpstreamRequestId   string
	CanViewModelRouting bool
	SortOptions         LogSortOptions
}

var logSortColumns = map[string]string{
	"created_at":    "created_at",
	"channel":       "channel_id",
	"user":          "username",
	"token_name":    "token_name",
	"model_name":    "model_name",
	"is_stream":     "is_stream",
	"prompt_tokens": "prompt_tokens",
	"quota":         "quota",
	"use_time":      "use_time",
}

func NewLogSortOptions(sortBy string, sortOrder string) LogSortOptions {
	normalizedSortBy := strings.ToLower(strings.TrimSpace(sortBy))
	normalizedSortOrder := strings.ToLower(strings.TrimSpace(sortOrder))
	if _, ok := logSortColumns[normalizedSortBy]; !ok {
		normalizedSortBy = "created_at"
		normalizedSortOrder = "desc"
	} else if normalizedSortOrder != "asc" {
		normalizedSortOrder = "desc"
	}
	return LogSortOptions{SortBy: normalizedSortBy, SortOrder: normalizedSortOrder}
}

func (options LogSortOptions) Apply(query *gorm.DB) *gorm.DB {
	columnName, ok := logSortColumns[options.SortBy]
	if !ok {
		columnName = "created_at"
	}
	query = query.Order(clause.OrderByColumn{
		Column: clause.Column{Table: "logs", Name: columnName},
		Desc:   options.SortOrder != "asc",
	})
	if columnName != "created_at" {
		query = query.Order(clause.OrderByColumn{
			Column: clause.Column{Table: "logs", Name: "created_at"},
			Desc:   true,
		})
	}
	tieBreakColumn := "id"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		tieBreakColumn = "request_id"
	}
	if columnName != tieBreakColumn {
		query = query.Order(clause.OrderByColumn{
			Column: clause.Column{Table: "logs", Name: tieBreakColumn},
			Desc:   true,
		})
	}
	return query
}

func resolveLogSortOptions(sortOptions []LogSortOptions) LogSortOptions {
	if len(sortOptions) == 0 {
		return NewLogSortOptions("", "")
	}
	return sortOptions[0]
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

const (
	maxDiagnosticHeaderValueBytes = 512
	maxDiagnosticHeaderBytes      = 4 * 1024
)

var diagnosticHeaderAllowlist = map[string]struct{}{
	"user-agent":                  {},
	"content-type":                {},
	"anthropic-version":           {},
	"anthropic-beta":              {},
	"x-app":                       {},
	"originator":                  {},
	"traceparent":                 {},
	"tracestate":                  {},
	"x-request-id":                {},
	"x-client-request-id":         {},
	"x-codex-beta-features":       {},
	"x-codex-parent-thread-id":    {},
	"x-codex-turn-metadata":       {},
	"x-codex-turn-state":          {},
	"x-codex-window-id":           {},
	"x-openai-memgen-request":     {},
	"x-openai-subagent":           {},
	"x-stainless-arch":            {},
	"x-stainless-lang":            {},
	"x-stainless-os":              {},
	"x-stainless-package-version": {},
	"x-stainless-retry-count":     {},
	"x-stainless-runtime":         {},
	"x-stainless-runtime-version": {},
	"x-stainless-timeout":         {},
}

func ensureOtherMap(other map[string]interface{}) map[string]interface{} {
	if other == nil {
		return make(map[string]interface{})
	}
	return other
}

func ensureAdminInfo(other map[string]interface{}) map[string]interface{} {
	other = ensureOtherMap(other)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok || adminInfo == nil {
		adminInfo = map[string]interface{}{}
		other["admin_info"] = adminInfo
	}
	return adminInfo
}

func diagnosticHeaderValue(name, value string) string {
	value = strings.TrimSpace(value)
	if strings.Contains(name, "session") || strings.Contains(name, "thread") {
		digest := sha256.Sum256([]byte(value))
		return "sha256:" + hex.EncodeToString(digest[:])[:16]
	}
	if len(value) > maxDiagnosticHeaderValueBytes {
		value = value[:maxDiagnosticHeaderValueBytes]
	}
	return value
}

func collectDiagnosticHeaders(c *gin.Context) map[string]string {
	result := make(map[string]string)
	if c == nil || c.Request == nil {
		return result
	}
	setting := operation_setting.GetLogDiagnosticSettingSnapshot()
	allowed := make(map[string]struct{}, len(diagnosticHeaderAllowlist)+len(setting.ExtraHeaders))
	for name := range diagnosticHeaderAllowlist {
		allowed[name] = struct{}{}
	}
	for _, name := range operation_setting.NormalizeLogDiagnosticHeaders(setting.ExtraHeaders) {
		if operation_setting.IsDiagnosticHeaderAllowed(name) {
			allowed[name] = struct{}{}
		}
	}
	names := make([]string, 0, len(c.Request.Header))
	for name := range c.Request.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	used := 0
	for _, headerName := range names {
		values := c.Request.Header.Values(headerName)
		name := strings.ToLower(strings.TrimSpace(headerName))
		if _, ok := allowed[name]; !ok || !operation_setting.IsDiagnosticHeaderAllowed(name) {
			continue
		}
		value := ""
		if len(values) > 0 {
			value = diagnosticHeaderValue(name, values[0])
		}
		if value == "" {
			continue
		}
		cost := len(name) + len(value) + 2
		if used+cost > maxDiagnosticHeaderBytes {
			break
		}
		result[name] = value
		used += cost
	}
	return result
}

func channelSnapshot(channelId int) map[string]interface{} {
	if channelId <= 0 {
		return nil
	}
	channel, err := CacheGetChannel(channelId)
	if err != nil || channel == nil {
		channel, err = GetChannelById(channelId, false)
		if err != nil || channel == nil {
			return nil
		}
	}
	actualName := strings.TrimSpace(channel.Name)
	aggregateName := strings.TrimSpace(channel.AggregateName)
	if aggregateName == "" {
		_ = HydrateChannelAggregateSnapshots([]*Channel{channel})
		aggregateName = strings.TrimSpace(channel.AggregateName)
	}
	snapshot := map[string]interface{}{
		"actual_channel_id":   channel.Id,
		"actual_channel_name": actualName,
	}
	if aggregateName != "" {
		snapshot["aggregate_name"] = aggregateName
	}
	return snapshot
}

func routePoolAggregateName(c *gin.Context) string {
	if c == nil || DB == nil || common.GetContextKeyInt(c, constant.ContextKeyUserModelRouteId) <= 0 {
		return ""
	}
	channelIds, ok := common.GetContextKeyType[[]int](c, constant.ContextKeyUserModelRouteChannel)
	if !ok || len(channelIds) == 0 {
		return ""
	}
	seen := make(map[int]struct{}, len(channelIds))
	normalizedIds := make([]int, 0, len(channelIds))
	for _, channelId := range channelIds {
		if channelId <= 0 {
			return ""
		}
		if _, exists := seen[channelId]; exists {
			continue
		}
		seen[channelId] = struct{}{}
		normalizedIds = append(normalizedIds, channelId)
	}
	if len(normalizedIds) == 0 {
		return ""
	}

	channels := make([]*Channel, 0, len(normalizedIds))
	if err := DB.Where("id IN ?", normalizedIds).Find(&channels).Error; err != nil || len(channels) != len(normalizedIds) {
		return ""
	}
	if err := HydrateChannelAggregateSnapshots(channels); err != nil {
		return ""
	}

	aggregateId := 0
	aggregateName := ""
	for _, channel := range channels {
		if channel == nil || channel.AggregateId == nil || *channel.AggregateId <= 0 {
			return ""
		}
		name := strings.TrimSpace(channel.AggregateName)
		if name == "" {
			return ""
		}
		if aggregateId == 0 {
			aggregateId = *channel.AggregateId
			aggregateName = name
			continue
		}
		if aggregateId != *channel.AggregateId {
			return ""
		}
	}
	return aggregateName
}

func appendLogDiagnostics(c *gin.Context, channelId int, isStream bool, other map[string]interface{}) map[string]interface{} {
	other = ensureOtherMap(other)
	transport := "http"
	if c != nil && common.GetContextKeyString(c, constant.ContextKeyRequestTransport) == "websocket" {
		transport = "websocket"
	} else if c != nil && c.Request != nil &&
		strings.EqualFold(strings.TrimSpace(c.Request.Header.Get("Upgrade")), "websocket") &&
		strings.Contains(strings.ToLower(c.Request.Header.Get("Connection")), "upgrade") {
		transport = "websocket"
	} else if isStream {
		transport = "sse"
	}
	other["transport"] = transport
	adminInfo := ensureAdminInfo(other)
	diagnostics := map[string]interface{}{}
	if c != nil && c.Request != nil {
		diagnostics["method"] = c.Request.Method
		if c.Request.URL != nil {
			diagnostics["path"] = c.Request.URL.Path
		}
		if c.Request.ContentLength >= 0 {
			diagnostics["request_size"] = c.Request.ContentLength
		}
	}
	if c != nil && c.Writer != nil {
		diagnostics["status_code"] = c.Writer.Status()
		if size := c.Writer.Size(); size >= 0 {
			diagnostics["response_size"] = size
		}
	}
	if c != nil {
		if value := common.GetContextKeyString(c, constant.ContextKeyClientName); value != "" {
			diagnostics["client"] = value
		}
		if value := common.GetContextKeyString(c, constant.ContextKeyClientDetectionRule); value != "" {
			diagnostics["client_rule"] = value
		}
		for key, target := range map[constant.ContextKey]string{
			constant.ContextKeyRequestProtocol:    "request_protocol",
			constant.ContextKeyUserModelRoutePool: "route_pool_name",
			constant.ContextKeyUserModelRouteId:   "route_rule_id",
		} {
			if key == constant.ContextKeyUserModelRouteId {
				if id := common.GetContextKeyInt(c, key); id > 0 {
					diagnostics[target] = id
				}
				continue
			}
			if value := common.GetContextKeyString(c, key); value != "" {
				diagnostics[target] = value
			}
		}
		for key, target := range map[constant.ContextKey]string{
			constant.ContextKeyUpstreamProtocol:        "upstream_protocol",
			constant.ContextKeyProtocolConverter:       "protocol_converter",
			constant.ContextKeyProtocolStateMode:       "protocol_state_mode",
			constant.ContextKeyProtocolLossyConversion: "protocol_lossy_conversion",
		} {
			if value := common.GetContextKeyString(c, key); value != "" {
				adminInfo[target] = value
			}
		}
		if started := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime); !started.IsZero() {
			diagnostics["duration_ms"] = time.Since(started).Milliseconds()
		}
		if operation_setting.GetLogDiagnosticSettingSnapshot().RecordIP {
			diagnostics["ip"] = c.ClientIP()
		}
		if upstreamRequestSize, ok := common.GetContextKeyType[int64](c, constant.ContextKeyUpstreamRequestSize); ok && upstreamRequestSize >= 0 {
			diagnostics["upstream_request_size"] = upstreamRequestSize
		}
		if usedChannels := c.GetStringSlice("use_channel"); len(usedChannels) > 0 {
			adminInfo["retry_chain"] = append([]string(nil), usedChannels...)
		}
	}
	if nodeName := strings.TrimSpace(common.NodeName); nodeName != "" {
		diagnostics["node"] = nodeName
	}
	if firstResponse, ok := other["frt"].(float64); ok && firstResponse >= 0 {
		diagnostics["first_response_ms"] = firstResponse
	}
	if snapshot := channelSnapshot(channelId); snapshot != nil {
		for key, value := range snapshot {
			adminInfo[key] = value
		}
		if aggregateName := routePoolAggregateName(c); aggregateName != "" {
			adminInfo["surface_channel_name"] = aggregateName
		} else if routePool, ok := diagnostics["route_pool_name"].(string); ok && strings.TrimSpace(routePool) != "" {
			adminInfo["surface_channel_name"] = strings.TrimSpace(routePool)
		} else if aggregateName, ok := snapshot["aggregate_name"].(string); ok && aggregateName != "" {
			adminInfo["surface_channel_name"] = aggregateName
		} else {
			adminInfo["surface_channel_name"] = snapshot["actual_channel_name"]
		}
	}
	if len(diagnostics) > 0 {
		other["diagnostics"] = diagnostics
	}
	setting := operation_setting.GetLogDiagnosticSettingSnapshot()
	if setting.RecordHeaders {
		if headers := collectDiagnosticHeaders(c); len(headers) > 0 {
			adminInfo["request_headers"] = headers
		}
	}
	if len(adminInfo) == 0 {
		delete(other, "admin_info")
	}
	return other
}

// responsesRequestBodySizeDiagnostics records field sizes without retaining
// request values. It is only used for the upstream buffering-capacity error.
func responsesRequestBodySizeDiagnostics(c *gin.Context, content string) map[string]any {
	if c == nil || c.Request == nil || c.Request.URL == nil || !strings.HasPrefix(c.Request.URL.Path, "/v1/responses") ||
		!strings.Contains(content, "Request body buffering capacity is exhausted") {
		return nil
	}
	value, exists := c.Get(common.KeyBodyStorage)
	if !exists {
		return nil
	}
	storage, ok := value.(common.BodyStorage)
	if !ok || storage == nil {
		return nil
	}

	fields := []string{
		"input", "tools", "instructions", "metadata", "client_metadata", "include",
		"context_management", "conversation", "prompt", "text", "moderation", "tool_choice",
	}
	results, err := common.ReadBodyJSONFields(storage, fields...)
	if err != nil {
		return nil
	}
	fieldBytes := make(map[string]int64, len(fields))
	for index, result := range results {
		if result.Exists() {
			fieldBytes[fields[index]] = int64(len(result.Raw))
		}
	}

	mediaFieldBytes := map[string]int64{}
	reader, err := storage.NewReader()
	if err != nil {
		return map[string]any{"body_bytes": storage.Size(), "top_level_field_bytes": fieldBytes}
	}
	walkErr := common.WalkJsonStrings(reader, func(path []string, fieldValue string) error {
		if len(path) < 2 || path[0] != "input" {
			return nil
		}
		leaf := strings.ToLower(path[len(path)-1])
		switch leaf {
		case "image", "image_url", "file_data", "file_url", "input_audio", "audio", "audio_url", "video", "video_url":
			mediaFieldBytes[leaf] += int64(len(fieldValue))
		case "url", "data":
			parent := strings.ToLower(path[len(path)-2])
			switch parent {
			case "image", "image_url", "file", "input_file", "input_audio", "audio", "audio_url", "video", "video_url", "inline_data":
				mediaFieldBytes[parent] += int64(len(fieldValue))
			case "content", "output":
				if leaf == "data" {
					mediaFieldBytes["data"] += int64(len(fieldValue))
				}
			}
		}
		return nil
	})
	_ = reader.Close()
	if walkErr != nil {
		mediaFieldBytes = nil
	}
	return map[string]any{
		"body_bytes":              storage.Size(),
		"top_level_field_bytes":   fieldBytes,
		"input_media_value_bytes": mediaFieldBytes,
	}
}

// logIPForStorage applies the global diagnostic switch. The historical
// per-user flag remains in the compatibility schema but no longer controls
// request or error log collection.
func logIPForStorage(c *gin.Context) string {
	if c == nil || !operation_setting.GetLogDiagnosticSettingSnapshot().RecordIP {
		return ""
	}
	return c.ClientIP()
}

func adminLogSurfaceName(log *Log, other map[string]interface{}) string {
	if adminInfo, ok := other["admin_info"].(map[string]interface{}); ok {
		for _, key := range []string{"surface_channel_name", "aggregate_name", "actual_channel_name"} {
			if name, ok := adminInfo[key].(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	if log == nil {
		return ""
	}
	return strings.TrimSpace(log.ChannelName)
}

// sanitizeAdminSelfLogInfo keeps the user-scoped administrator view limited to
// model-routing fields. The global administrator log endpoint returns the
// complete diagnostic snapshot separately; personal log views must not expose
// unrelated audit, header, IP, or quota internals merely because the viewer is
// an administrator.
func sanitizeAdminSelfLogInfo(other map[string]interface{}) {
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok {
		return
	}
	allowed := map[string]struct{}{
		"is_model_mapped":     {},
		"upstream_model_name": {},
		"po":                  {},
	}
	filtered := make(map[string]interface{}, len(allowed))
	for key := range allowed {
		if value, exists := adminInfo[key]; exists {
			filtered[key] = value
		}
	}
	if len(filtered) == 0 {
		delete(other, "admin_info")
		return
	}
	other["admin_info"] = filtered
}

const logModelNameScopeRequested = "requested"

// withRequestedModelNameScope marks model_name as the client-requested model.
// The marker is written only at the final server-side log boundary, so older
// rows without it are treated as having unknown provenance in user views.
func withRequestedModelNameScope(other map[string]interface{}, modelName string) map[string]interface{} {
	if modelName == "" {
		return other
	}

	scopedOther := make(map[string]interface{}, len(other)+1)
	for key, value := range other {
		scopedOther[key] = value
	}
	adminInfo := map[string]interface{}{}
	if existingAdminInfo, ok := other["admin_info"].(map[string]interface{}); ok {
		adminInfo = make(map[string]interface{}, len(existingAdminInfo)+1)
		for key, value := range existingAdminInfo {
			adminInfo[key] = value
		}
	}
	adminInfo["model_name_scope"] = logModelNameScopeRequested
	scopedOther["admin_info"] = adminInfo
	return scopedOther
}

func hasRequestedModelNameScope(other map[string]interface{}) bool {
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok {
		return false
	}
	modelNameScope, ok := adminInfo["model_name_scope"].(string)
	return ok && modelNameScope == logModelNameScopeRequested
}

func applyUserVisibleModelFilter(tx *gorm.DB, columnPrefix string, modelName string) (*gorm.DB, error) {
	if modelName == "" {
		return tx, nil
	}
	if strings.Contains(modelName, "%") {
		return nil, errors.New("model filter is not available")
	}

	// Requiring the server-written provenance marker prevents historical rows
	// whose raw model_name was an upstream route from matching a public name.
	markerPattern := `%"model_name_scope":"` + logModelNameScopeRequested + `"%`
	markerCondition, markerPattern, err := buildLogLikeCondition(columnPrefix+"other", markerPattern)
	if err != nil {
		return nil, err
	}
	return tx.Where(columnPrefix+"model_name = ?", modelName).
		Where(markerCondition, markerPattern), nil
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func isASCIIAlphaNumeric(value byte) bool {
	return value >= 'a' && value <= 'z' ||
		value >= 'A' && value <= 'Z' ||
		value >= '0' && value <= '9'
}

func blocksModelReferenceBoundary(content string, adjacentIndex int, direction int) bool {
	if adjacentIndex < 0 || adjacentIndex >= len(content) {
		return false
	}
	adjacent := content[adjacentIndex]
	if isASCIIAlphaNumeric(adjacent) || adjacent == '_' || adjacent == '-' {
		return true
	}
	if adjacent != '.' {
		return false
	}
	beyondIndex := adjacentIndex + direction
	return beyondIndex >= 0 && beyondIndex < len(content) && isASCIIAlphaNumeric(content[beyondIndex])
}

func replaceExactModelReferences(content string, upstreamModelName string, publicModelName string) string {
	if content == "" || upstreamModelName == "" {
		return content
	}

	type matchRange struct {
		start int
		end   int
	}
	matches := make([]matchRange, 0, 1)
	for searchFrom := 0; searchFrom < len(content); {
		relativeStart := strings.Index(content[searchFrom:], upstreamModelName)
		if relativeStart == -1 {
			break
		}
		start := searchFrom + relativeStart
		end := start + len(upstreamModelName)
		leftBoundary := !blocksModelReferenceBoundary(content, start-1, -1)
		rightBoundary := !blocksModelReferenceBoundary(content, end, 1)
		if leftBoundary && rightBoundary {
			matches = append(matches, matchRange{start: start, end: end})
		}
		searchFrom = end
	}
	if len(matches) == 0 {
		return content
	}

	var sanitized strings.Builder
	sanitized.Grow(len(content))
	lastEnd := 0
	for _, match := range matches {
		sanitized.WriteString(content[lastEnd:match.start])
		sanitized.WriteString(publicModelName)
		lastEnd = match.end
	}
	sanitized.WriteString(content[lastEnd:])
	return sanitized.String()
}

func containsFoldedModelReference(content string, modelName string) bool {
	if content == "" || modelName == "" || len(content) < len(modelName) {
		return false
	}
	for start := 0; start+len(modelName) <= len(content); start++ {
		end := start + len(modelName)
		if !strings.EqualFold(content[start:end], modelName) {
			continue
		}
		leftBlocked := blocksSensitiveModelReferenceBoundary(content, start-1, -1)
		rightBlocked := blocksSensitiveModelReferenceBoundary(content, end, 1)
		if !leftBlocked && !rightBlocked {
			return true
		}
	}
	return false
}

func blocksSensitiveModelReferenceBoundary(content string, adjacentIndex int, direction int) bool {
	if adjacentIndex < 0 || adjacentIndex >= len(content) {
		return false
	}
	adjacent := content[adjacentIndex]
	if isASCIIAlphaNumeric(adjacent) {
		return true
	}
	if adjacent != '.' {
		return false
	}
	beyondIndex := adjacentIndex + direction
	return direction > 0 && beyondIndex >= 0 && beyondIndex < len(content) &&
		content[beyondIndex] >= '0' && content[beyondIndex] <= '9'
}

func hasPercentEscape(value string) bool {
	isHex := func(char byte) bool {
		return char >= '0' && char <= '9' ||
			char >= 'a' && char <= 'f' ||
			char >= 'A' && char <= 'F'
	}
	for i := 0; i+2 < len(value); i++ {
		if value[i] == '%' && isHex(value[i+1]) && isHex(value[i+2]) {
			return true
		}
	}
	return false
}

func containsObfuscatedModelReference(content string, upstreamModelName string) bool {
	canonical := content
	for range 4 {
		if containsFoldedModelReference(canonical, upstreamModelName) {
			return true
		}
		changed := false
		if hasPercentEscape(canonical) {
			unescaped, err := url.PathUnescape(canonical)
			if err != nil || unescaped == canonical {
				return true
			}
			canonical = unescaped
			changed = true
		}
		unescaped := html.UnescapeString(canonical)
		if unescaped != canonical {
			canonical = unescaped
			changed = true
		}
		if !changed {
			break
		}
	}
	if containsFoldedModelReference(canonical, upstreamModelName) ||
		hasPercentEscape(canonical) ||
		html.UnescapeString(canonical) != canonical {
		return true
	}
	// Escaped JSON/path fragments cannot be proven safe without knowing the
	// upstream's encoding convention, so routed diagnostics containing them
	// remain fail-closed.
	return strings.Contains(canonical, `\`)
}

func sanitizeRoutedErrorText(content string, upstreamModelNames []string, publicModelName string) (string, bool) {
	requestedModelPlaceholder := "\x00"
	for {
		placeholderConflict := strings.Contains(content, requestedModelPlaceholder)
		placeholderConflict = placeholderConflict || strings.Contains(publicModelName, requestedModelPlaceholder)
		for _, upstreamModelName := range upstreamModelNames {
			placeholderConflict = placeholderConflict || strings.Contains(upstreamModelName, requestedModelPlaceholder)
		}
		if !placeholderConflict {
			break
		}
		requestedModelPlaceholder += "\x00"
	}
	// Protect occurrences that are already the public requested identity before
	// replacing the shorter upstream name. This keeps sanitization idempotent
	// when, for example, public "openai/gpt-4" contains upstream "gpt-4".
	sanitized := replaceExactModelReferences(content, publicModelName, requestedModelPlaceholder)
	for _, upstreamModelName := range upstreamModelNames {
		sanitized = replaceExactModelReferences(sanitized, upstreamModelName, requestedModelPlaceholder)
	}
	for _, upstreamModelName := range upstreamModelNames {
		if containsObfuscatedModelReference(sanitized, upstreamModelName) {
			return "", false
		}
	}
	return strings.ReplaceAll(sanitized, requestedModelPlaceholder, publicModelName), true
}

func retainPublicLogDiagnostics(other map[string]interface{}) {
	diagnostics, ok := other["diagnostics"].(map[string]interface{})
	if !ok {
		delete(other, "diagnostics")
		return
	}

	publicDiagnostics := make(map[string]interface{}, 3)
	for _, field := range []string{"client", "client_rule", "request_protocol"} {
		value, ok := diagnostics[field].(string)
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		publicDiagnostics[field] = value
	}
	if len(publicDiagnostics) == 0 {
		delete(other, "diagnostics")
		return
	}
	other["diagnostics"] = publicDiagnostics
}

func retainPublicStreamStatus(other map[string]interface{}, allowErrorText bool, upstreamModelNames []string, publicModelName string) {
	streamStatus, ok := other["stream_status"].(map[string]interface{})
	if !ok {
		delete(other, "stream_status")
		return
	}

	publicStatus := make(map[string]interface{}, 5)
	for _, field := range []string{"status", "end_reason"} {
		if value, ok := streamStatus[field].(string); ok {
			publicStatus[field] = value
		}
	}
	if value, exists := streamStatus["error_count"]; exists {
		switch value.(type) {
		case int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64,
			float32, float64, json.Number:
			publicStatus["error_count"] = value
		}
	}

	if allowErrorText {
		if endError, ok := streamStatus["end_error"].(string); ok {
			if len(upstreamModelNames) == 0 {
				publicStatus["end_error"] = endError
			} else if sanitized, safe := sanitizeRoutedErrorText(endError, upstreamModelNames, publicModelName); safe {
				publicStatus["end_error"] = sanitized
			}
		}

		errorMessages := make([]string, 0)
		switch errors := streamStatus["errors"].(type) {
		case []string:
			errorMessages = append(errorMessages, errors...)
		case []interface{}:
			for _, value := range errors {
				if message, ok := value.(string); ok {
					errorMessages = append(errorMessages, message)
				}
			}
		}
		publicErrors := make([]string, 0, len(errorMessages))
		for _, message := range errorMessages {
			if len(upstreamModelNames) == 0 {
				publicErrors = append(publicErrors, message)
				continue
			}
			if sanitized, safe := sanitizeRoutedErrorText(message, upstreamModelNames, publicModelName); safe {
				publicErrors = append(publicErrors, sanitized)
			}
		}
		if len(publicErrors) > 0 {
			publicStatus["errors"] = publicErrors
		}
	}

	if len(publicStatus) == 0 {
		delete(other, "stream_status")
		return
	}
	other["stream_status"] = publicStatus
}

func formatUserLogs(logs []*Log, startIdx int, routingViews ...bool) {
	canViewModelRouting := len(routingViews) > 0 && routingViews[0]
	for i := range logs {
		if logs[i].Type == LogTypeError || logs[i].Type == LogTypeRefund {
			logs[i].Content = common.PublicErrorText(logs[i].Content)
		}
		if !canViewModelRouting {
			logs[i].ChannelId = 0
			logs[i].ChannelName = ""
			logs[i].UpstreamRequestId = ""
		} else {
			// Admin self-log views still contain user-scoped plugin history. Apply
			// the stored-string redaction before decoding, then restrict admin_info
			// below to the model-routing fields allowed in this view.
			logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
		}
		var otherMap map[string]interface{}
		parseErr := common.DecodeJsonUseNumber(strings.NewReader(logs[i].Other), &otherMap)
		if !canViewModelRouting && (parseErr != nil || len(otherMap) == 0) {
			// Empty or malformed historical metadata cannot prove that model_name
			// is the client-requested identity, so omit both uncertain fields.
			logs[i].ModelName = ""
			if logs[i].Type == LogTypeError {
				logs[i].Content = ""
			}
			logs[i].Other = common.MapToJsonStr(map[string]interface{}{})
			continue
		}
		if otherMap != nil {
			delete(otherMap, "root_info")
			if canViewModelRouting {
				logs[i].ChannelName = adminLogSurfaceName(logs[i], otherMap)
				sanitizeAdminSelfLogInfo(otherMap)
				retainPublicLogDiagnostics(otherMap)
				delete(otherMap, "audit_info")
				delete(otherMap, "request_conversion")
				delete(otherMap, "request_path")
			}
			modelNameIsRequested := hasRequestedModelNameScope(otherMap)
			modelRoutingChecked := false
			upstreamModelNames := make([]string, 0, 2)
			if upstreamModelName, ok := otherMap["upstream_model_name"].(string); ok && upstreamModelName != "" {
				upstreamModelNames = append(upstreamModelNames, upstreamModelName)
			}
			if !canViewModelRouting {
				if adminInfo, ok := otherMap["admin_info"].(map[string]interface{}); ok {
					modelRoutingChecked, _ = adminInfo["model_routing_checked"].(bool)
					if upstreamModelName, ok := adminInfo["upstream_model_name"].(string); ok && upstreamModelName != "" {
						if len(upstreamModelNames) == 0 || upstreamModelNames[0] != upstreamModelName {
							upstreamModelNames = append(upstreamModelNames, upstreamModelName)
						}
					}
				}
			}
			if !canViewModelRouting {
				retainPublicStreamStatus(
					otherMap,
					modelNameIsRequested && modelRoutingChecked,
					upstreamModelNames,
					logs[i].ModelName,
				)
				// Remove administrator-only diagnostics and historical top-level
				// channel fields. Frontend hiding is only a second line of defense.
				delete(otherMap, "admin_info")
				delete(otherMap, "audit_info")
				delete(otherMap, "channel_id")
				delete(otherMap, "channel_name")
				delete(otherMap, "request_conversion")
				delete(otherMap, "request_path")
				retainPublicLogDiagnostics(otherMap)
				if !modelNameIsRequested {
					// Historical rows may contain the routed upstream model in
					// model_name. Without server-written provenance it is unsafe to
					// expose the value, even when it matches a current public model.
					logs[i].ModelName = ""
				}
				// Historical logs stored model-routing details at the top level.
				delete(otherMap, "is_model_mapped")
				delete(otherMap, "upstream_model_name")
				// Historical parameter-override audits may contain the routed model.
				delete(otherMap, "po")
				if logs[i].Type == LogTypeError {
					if !modelNameIsRequested || !modelRoutingChecked {
						// Historical rows and writers that did not explicitly complete
						// routing analysis cannot prove their diagnostics are public-safe.
						logs[i].Content = ""
						delete(otherMap, "error_code")
						delete(otherMap, "error_type")
					} else if len(upstreamModelNames) > 0 {
						if sanitized, safe := sanitizeRoutedErrorText(logs[i].Content, upstreamModelNames, logs[i].ModelName); safe {
							logs[i].Content = sanitized
						} else {
							logs[i].Content = ""
						}
						for _, field := range []string{"error_code", "error_type"} {
							value, ok := otherMap[field].(string)
							if !ok {
								continue
							}
							if sanitized, safe := sanitizeRoutedErrorText(value, upstreamModelNames, logs[i].ModelName); safe {
								otherMap[field] = sanitized
							} else {
								delete(otherMap, field)
							}
						}
					}
				} else {
					for _, upstreamModelName := range upstreamModelNames {
						publicModelName := logs[i].ModelName
						modelNameMatchesUpstream := publicModelName == upstreamModelName ||
							strings.TrimSuffix(publicModelName, ratio_setting.CompactModelSuffix) == upstreamModelName &&
								strings.HasSuffix(publicModelName, ratio_setting.CompactModelSuffix)
						if modelNameMatchesUpstream {
							publicModelName = ""
						}
						logs[i].Content = replaceExactModelReferences(logs[i].Content, upstreamModelName, publicModelName)
					}
				}
				modelNameMatchesUpstream := false
				for _, upstreamModelName := range upstreamModelNames {
					if logs[i].ModelName == upstreamModelName ||
						strings.HasSuffix(logs[i].ModelName, ratio_setting.CompactModelSuffix) &&
							strings.TrimSuffix(logs[i].ModelName, ratio_setting.CompactModelSuffix) == upstreamModelName {
						modelNameMatchesUpstream = true
						break
					}
				}
				if modelNameMatchesUpstream {
					// Legacy realtime logs persisted only the routed model in model_name.
					// The requested model cannot be reconstructed safely, so omit it.
					logs[i].ModelName = ""
				}
			}
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
		if !canViewModelRouting {
			logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityUser)
		}
	}
	assignDisplayLogIds(logs, startIdx)
}

func formatAdminLogs(logs []*Log) {
	for _, log := range logs {
		if log == nil {
			continue
		}
		if log.Type == LogTypeError || log.Type == LogTypeRefund {
			log.Content = common.PublicErrorText(log.Content)
		}
		var other map[string]interface{}
		err := common.DecodeJsonUseNumber(strings.NewReader(log.Other), &other)
		if err != nil || other == nil {
			continue
		}
		if surfaceName := adminLogSurfaceName(log, other); surfaceName != "" {
			log.ChannelName = surfaceName
		}
		delete(other, "root_info")
		log.Other = formatLogOtherJSON(common.MapToJsonStr(other), logOtherVisibilityAdmin)
	}
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
func FormatAdminLogs(logs []*Log) {
	formatAdminLogs(logs)
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics.
func FormatRootLogs(logs []*Log) {
	for _, log := range logs {
		if log == nil {
			continue
		}
		var other map[string]interface{}
		if err := common.DecodeJsonUseNumber(strings.NewReader(log.Other), &other); err == nil && other != nil {
			if surfaceName := adminLogSurfaceName(log, other); surfaceName != "" {
				log.ChannelName = surfaceName
			}
		}
		log.Other = formatLogOtherJSON(log.Other, logOtherVisibilityRoot)
	}
}

func (log *Log) formatForViewer(visibility logOtherVisibility) {
	if log.Type == LogTypeError || log.Type == LogTypeRefund {
		log.Content = common.PublicErrorText(log.Content)
	}
	log.Other = common.PublicErrorFieldsJSON(formatLogOtherJSON(log.Other, visibility))
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0, false)
	return logs, err
}

func RecordLog(userId int, logType int, content *common.Message) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   other.setContent([]*common.Message{content}),
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError(common.LogText("failed to encode log admin info: %s", err.Error()))
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLoginLog writes new login events to the independent audit table.
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// other 包含 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

func RecordTopupLog(userId int, content *common.Message, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   other.setContent([]*common.Message{content}),
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record topup log: %s", err.Error()))
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther) {
	logger.LogInfo(c, common.LogText("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherMap := appendLogDiagnostics(c, channelId, isStream, other.Snapshot())
	if bodyDiagnostics := responsesRequestBodySizeDiagnostics(c, content); bodyDiagnostics != nil {
		if diagnostics, ok := otherMap["diagnostics"].(map[string]any); ok {
			diagnostics["request_body_size_breakdown"] = bodyDiagnostics
		}
	}
	otherStr := common.MapToJsonStr(withRequestedModelNameScope(otherMap, modelName))
	log := &Log{
		UserId:            userId,
		Username:          username,
		CreatedAt:         common.GetTimestamp(),
		Type:              LogTypeError,
		Content:           content,
		PromptTokens:      0,
		CompletionTokens:  0,
		TokenName:         tokenName,
		ModelName:         modelName,
		Quota:             0,
		ChannelId:         channelId,
		TokenId:           tokenId,
		UseTime:           useTimeSeconds,
		IsStream:          isStream,
		Group:             group,
		Ip:                logIPForStorage(c),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int `json:"channel_id"`
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	// TokenUsed optionally overrides the token count aggregated into usage
	// statistics (quota_data). Callers that can normalize cache semantics (for
	// example Anthropic-style usage, whose prompt excludes cache reads) set it to
	// the full input + output total. When zero, prompt + completion is used.
	TokenUsed           int               `json:"token_used"`
	CacheReadTokens     int64             `json:"cache_read_tokens"`
	CacheCreationTokens int64             `json:"cache_creation_tokens"`
	ModelName           string            `json:"model_name"`
	TokenName           string            `json:"token_name"`
	Quota               int               `json:"quota"`
	Content             []*common.Message `json:"content"`
	TokenId             int               `json:"token_id"`
	UseTimeSeconds      int               `json:"use_time_seconds"`
	IsStream            bool              `json:"is_stream"`
	Group               string            `json:"group"`
	Other               *LogOther         `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	// Request plugin report hooks read what the request settled, whether or
	// not consume logs are kept.
	common.SetContextKey(c, constant.ContextKeyConsumeLog, &params)
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, common.LogText("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	other := params.Other
	if other == nil {
		other = NewLogOther()
	}
	content := other.setContent(params.Content)
	otherMap := appendLogDiagnostics(c, params.ChannelId, params.IsStream, other.Snapshot())
	otherStr := common.MapToJsonStr(withRequestedModelNameScope(otherMap, params.ModelName))
	log := &Log{
		UserId:            userId,
		Username:          username,
		CreatedAt:         createdAt,
		Type:              LogTypeConsume,
		Content:           content,
		PromptTokens:      params.PromptTokens,
		CompletionTokens:  params.CompletionTokens,
		TokenName:         params.TokenName,
		ModelName:         params.ModelName,
		Quota:             params.Quota,
		ChannelId:         params.ChannelId,
		TokenId:           params.TokenId,
		UseTime:           params.UseTimeSeconds,
		IsStream:          params.IsStream,
		Group:             params.Group,
		Ip:                logIPForStorage(c),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
	if common.DataExportEnabled {
		tokenUsed := params.PromptTokens + params.CompletionTokens
		if params.TokenUsed > 0 {
			tokenUsed = params.TokenUsed
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:              userId,
			Username:            username,
			ModelName:           params.ModelName,
			ModelScope:          QuotaModelScopeRequested,
			Quota:               params.Quota,
			CreatedAt:           createdAt,
			TokenUsed:           tokenUsed,
			CacheReadTokens:     params.CacheReadTokens,
			CacheCreationTokens: params.CacheCreationTokens,
			UseGroup:            params.Group,
			TokenID:             params.TokenId,
			ChannelID:           params.ChannelId,
			NodeName:            common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   []*common.Message
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     *LogOther
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	other := params.Other
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   other.setContent(params.Content),
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     common.MapToJsonStr(withRequestedModelNameScope(params.Other.Snapshot(), params.ModelName)),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record task billing log: %s", err.Error()))
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:     params.UserId,
			Username:   username,
			ModelName:  params.ModelName,
			ModelScope: QuotaModelScopeRequested,
			Quota:      params.Quota,
			CreatedAt:  createdAt,
			UseGroup:   params.Group,
			TokenID:    params.TokenId,
			ChannelID:  params.ChannelId,
			NodeName:   nodeName,
		})
	}
}

func (f LogFilter) apply(tx *gorm.DB) (*gorm.DB, error) {
	var err error
	if f.Type != LogTypeUnknown {
		tx = tx.Where("logs.type = ?", f.Type)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", f.ModelName); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", f.Username); err != nil {
		return nil, err
	}
	if f.TokenName != "" {
		tx = tx.Where("logs.token_name = ?", f.TokenName)
	}
	if f.RequestId != "" {
		tx = tx.Where("logs.request_id = ?", f.RequestId)
	}
	if f.UpstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", f.UpstreamRequestId)
	}
	if f.StartTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", f.StartTimestamp)
	}
	if f.EndTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", f.EndTimestamp)
	}
	if f.Channel != 0 {
		tx = tx.Where("logs.channel_id = ?", f.Channel)
	}
	if f.AggregateId > 0 && DB != nil {
		var memberChannelIds []int
		if err := DB.Model(&Channel{}).Where("aggregate_id = ?", f.AggregateId).Pluck("id", &memberChannelIds).Error; err != nil {
			return nil, err
		}
		if len(memberChannelIds) == 0 {
			tx = tx.Where("1 = 0")
		} else {
			tx = tx.Where("logs.channel_id IN ?", memberChannelIds)
		}
	}
	if f.Group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", f.Group)
	}
	return tx, nil
}

func (f LogFilter) applyForUser(tx *gorm.DB) (*gorm.DB, error) {
	modelName := f.ModelName
	f.ModelName = ""
	var err error
	if tx, err = f.apply(tx); err != nil || modelName == "" {
		return tx, err
	}
	if f.CanViewModelRouting {
		return applyExplicitLogTextFilter(tx, "logs.model_name", modelName)
	}
	return applyUserVisibleModelFilter(tx, "logs.", modelName)
}

func GetAllLogs(filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB)
	if err != nil {
		return nil, 0, err
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = resolveLogSortOptions([]LogSortOptions{filter.SortOptions}).Apply(tx).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}
	return logs, total, err
}

func GetUserLogs(userId int, filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx := LOG_DB.Where("logs.user_id = ?", userId)
	if tx, err = filter.applyForUser(tx); err != nil {
		return nil, 0, err
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgLogQueryFailed, nil)
	}
	err = resolveLogSortOptions([]LogSortOptions{filter.SortOptions}).Apply(tx).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, i18n.NewError(i18n.MsgLogQueryFailed, nil)
	}

	formatUserLogs(logs, startIdx, filter.CanViewModelRouting)
	return logs, total, err
}

// StreamAllLogs calls fn with each log matching filter, newest first, as an
// administrator with role sees it. Rows are read one at a time, so an export
// never holds the whole result in memory.
func StreamAllLogs(ctx context.Context, filter LogFilter, role int, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx))
	if err != nil {
		return err
	}
	visibility := logOtherVisibilityAdmin
	if role >= common.RoleRootUser {
		visibility = logOtherVisibilityRoot
	}
	channelNames := make(map[int]string)
	return streamLogs(tx, "logs.created_at desc, logs.id desc", func(log *Log) error {
		if log.Type == LogTypeError || log.Type == LogTypeRefund {
			log.Content = common.PublicErrorText(log.Content)
		}
		if log.ChannelId != 0 {
			name, ok := channelNames[log.ChannelId]
			if !ok {
				if channel, err := CacheGetChannel(log.ChannelId); err == nil {
					name = channel.Name
				}
				channelNames[log.ChannelId] = name
			}
			log.ChannelName = name
		}
		var other map[string]interface{}
		if err := common.DecodeJsonUseNumber(strings.NewReader(log.Other), &other); err == nil && other != nil {
			if surfaceName := adminLogSurfaceName(log, other); surfaceName != "" {
				log.ChannelName = surfaceName
			}
			if role < common.RoleRootUser {
				delete(other, "root_info")
				log.Other = formatLogOtherJSON(common.MapToJsonStr(other), visibility)
				return fn(log)
			}
		}
		log.Other = formatLogOtherJSON(log.Other, visibility)
		return fn(log)
	})
}

// StreamUserLogs is StreamAllLogs for one user's own logs, shaped like the
// user log list.
func StreamUserLogs(ctx context.Context, userId int, filter LogFilter, fn func(*Log) error) error {
	tx, err := filter.applyForUser(LOG_DB.WithContext(ctx).Where("logs.user_id = ?", userId))
	if err != nil {
		return err
	}
	count := 0
	return streamLogs(tx, "logs.id desc", func(log *Log) error {
		count++
		log.Id = count
		log.ChannelName = ""
		log.formatForViewer(logOtherVisibilityUser)
		return fn(log)
	})
}

func streamLogs(tx *gorm.DB, order string, fn func(*Log) error) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	rows, err := tx.Model(&Log{}).Order(order).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var log Log
		if err := LOG_DB.ScanRows(rows, &log); err != nil {
			return err
		}
		if err := fn(&log); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return reportDirectDatabaseError(tx, err)
	}
	return nil
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string) (stat Stat, err error) {
	logs, err := applyExplicitLogTextFilter(LOG_DB, "logs.username", username)
	if err != nil {
		return stat, err
	}
	return sumUsedQuota(logs, startTimestamp, endTimestamp, modelName, tokenName, channel, group)
}

func sumUsedQuota(logs *gorm.DB, startTimestamp, endTimestamp int64, modelName, tokenName string, channel int, group string) (stat Stat, err error) {
	filter := LogFilter{Type: LogTypeConsume, ModelName: modelName, TokenName: tokenName, Channel: channel, Group: group}
	logs, err = filter.apply(logs.Table("logs"))
	if err != nil {
		return stat, err
	}
	// Quota uses the requested time range. Rates use the same logs over the last minute.
	logs = logs.Session(&gorm.Session{})
	quotaQuery := logs.Select("COALESCE(sum(quota), 0) quota")
	if startTimestamp != 0 {
		quotaQuery = quotaQuery.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		quotaQuery = quotaQuery.Where("created_at <= ?", endTimestamp)
	}
	rpmTpmQuery := logs.Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm").
		Where("created_at >= ?", time.Now().Add(-time.Minute).Unix())
	if err := quotaQuery.Scan(&stat).Error; err != nil {
		common.SysError(common.LogText("failed to query log stat: %s", err.Error()))
		return stat, common.NewMessage("Failed to query statistics")
	}
	var rpmTpmStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rpmTpmStat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, i18n.NewError(i18n.MsgLogStatQueryFailed, nil)
	}
	stat.Rpm = rpmTpmStat.Rpm
	stat.Tpm = rpmTpmStat.Tpm

	return stat, nil
}

// SumUserUsedQuota returns self-service usage statistics. When a model filter
// is present it only includes rows whose model_name was explicitly marked as
// the client-requested identity at the server-side log boundary.
func SumUserUsedQuota(userId int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, channel int, group string) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(quota), 0) quota").Where("user_id = ?", userId)
	rpmTpmQuery := LOG_DB.Table("logs").
		Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm").
		Where("user_id = ?", userId)

	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyUserVisibleModelFilter(tx, "", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyUserVisibleModelFilter(rpmTpmQuery, "", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query user log stat: " + err.Error())
		return stat, i18n.NewError(i18n.MsgLogStatQueryFailed, nil)
	}
	var rpmTpmStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rpmTpmStat).Error; err != nil {
		common.SysError("failed to query user rpm/tpm stat: " + err.Error())
		return stat, i18n.NewError(i18n.MsgLogStatQueryFailed, nil)
	}
	stat.Rpm = rpmTpmStat.Rpm
	stat.Tpm = rpmTpmStat.Tpm

	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
