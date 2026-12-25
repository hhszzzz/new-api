package protocolstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/cachex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service/channelcompat"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const (
	stateCacheNamespace cachex.Namespace = "protocol_bridge:responses:v1"
	ownerCacheNamespace cachex.Namespace = "protocol_bridge:responses_owner:v1"
	stateCacheCapacity                   = 4096
	stateVersion                         = 1
)

type ResponseNode struct {
	Version              int             `json:"version"`
	UserID               int             `json:"user_id"`
	TokenID              int             `json:"token_id"`
	PublicResponseID     string          `json:"public_response_id"`
	ParentResponseID     string          `json:"parent_response_id,omitempty"`
	ChannelID            int             `json:"channel_id"`
	RequestProtocol      string          `json:"request_protocol"`
	UpstreamProtocol     string          `json:"upstream_protocol"`
	BridgeManaged        bool            `json:"bridge_managed,omitempty"`
	UpstreamResponseID   string          `json:"upstream_response_id,omitempty"`
	UpstreamStored       bool            `json:"upstream_stored"`
	PublicModel          string          `json:"public_model"`
	UpstreamModel        string          `json:"upstream_model,omitempty"`
	NormalizedInput      json.RawMessage `json:"normalized_input"`
	NormalizedOutput     json.RawMessage `json:"normalized_output"`
	NormalizedTools      json.RawMessage `json:"normalized_tools,omitempty"`
	Turn                 int             `json:"turn"`
	CumulativeStateBytes int             `json:"cumulative_state_bytes"`
	CreatedAt            int64           `json:"created_at"`
}

type SelectionBinding struct {
	ChannelID        int
	UpstreamProtocol channelcompat.Protocol
}

type pendingKind string

const (
	pendingResponses pendingKind = "responses"
	pendingMessages  pendingKind = "messages"
)

type pendingState struct {
	kind                     pendingKind
	stream                   bool
	publicID                 string
	publicModel              string
	upstreamModel            string
	channelID                int
	requestProtocol          string
	upstreamProtocol         string
	bridgeManaged            bool
	persistState             bool
	stateReason              string
	parent                   *ResponseNode
	parentResponseID         string
	originalInput            json.RawMessage
	normalizedTools          json.RawMessage
	continuationID           string
	upstreamResponseID       string
	upstreamStored           bool
	normalizedOutput         json.RawMessage
	streamOutput             []capturedResponsesOutput
	completed                bool
	terminal                 bool
	usedContinuation         bool
	continuationAcknowledged bool

	messageSelection *messageSelection
	assistantMessage json.RawMessage
	claudeBlocks     map[int]*dto.ClaudeMediaMessage
	upstreamOutput   []json.RawMessage
}

type capturedResponsesOutput struct {
	outputIndex    int
	hasOutputIndex bool
	item           json.RawMessage
}

type clientStoreMode int

const (
	clientStoreMissing clientStoreMode = iota
	clientStoreTrue
	clientStoreFalse
	clientStoreInvalid
)

// parseResponsesClientStore classifies the client's original store intent.
// Only a literal JSON false opts out of gateway persistence: null keeps the
// documented default-storable Responses semantics, and any other JSON value is
// forwarded unchanged for the upstream to validate rather than being treated
// as an opt-out.
func parseResponsesClientStore(raw json.RawMessage) clientStoreMode {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null":
		return clientStoreMissing
	case "true":
		return clientStoreTrue
	case "false":
		return clientStoreFalse
	default:
		return clientStoreInvalid
	}
}

type responseNodeCodec struct{}

func (responseNodeCodec) Encode(value ResponseNode) (string, error) {
	data, err := common.Marshal(value)
	return string(data), err
}

func (responseNodeCodec) Decode(value string) (ResponseNode, error) {
	var node ResponseNode
	err := common.UnmarshalJsonStr(value, &node)
	return node, err
}

var (
	cacheMu            sync.Mutex
	responseStateCache *cachex.HybridCache[ResponseNode]
	responseOwnerCache *cachex.HybridCache[string]
	messageStateCache  *cachex.HybridCache[MessageSession]
	warnNoRedisOnce    sync.Once
)

func Enabled() bool {
	settings := model_setting.GetGlobalSettings()
	if settings.ProtocolPolicy == nil {
		return settings.ProtocolBridgePolicy.Enabled
	}
	return settings.EffectiveProtocolPolicy().StateScope == hostdto.ProtocolStateAll
}

func Active(c *gin.Context) bool {
	return getPending(c, "") != nil
}

func ResolveSelectionBinding(c *gin.Context, requestPath, publicModel string, body []byte) (*SelectionBinding, error) {
	if c == nil {
		return nil, nil
	}
	path := strings.Split(strings.TrimSpace(requestPath), "?")[0]
	switch path {
	case "/v1/responses", "/v1/responses/compact":
		if path == "/v1/responses/compact" {
			publicModel = strings.TrimSuffix(publicModel, ratio_setting.CompactModelSuffix)
		}
		var request struct {
			PreviousResponseID string `json:"previous_response_id"`
		}
		if err := common.Unmarshal(body, &request); err != nil {
			return nil, err
		}
		previousID := strings.TrimSpace(request.PreviousResponseID)
		if previousID == "" {
			return nil, nil
		}
		node, managed, err := findResponseNode(c, previousID, publicModel)
		if err != nil {
			return nil, err
		}
		if !managed {
			if Enabled() {
				return nil, fmt.Errorf("previous_response_id is unknown or expired")
			}
			return nil, nil
		}
		common.SetContextKey(c, constant.ContextKeyProtocolStateParent, node)
		features, err := channelcompat.ExtractRequestFeatureSet(channelcompat.ProtocolResponses, body)
		if err != nil {
			return nil, err
		}
		chain, err := loadResponseHistoryChain(c, node, responseNodeUsesBridgeState(node))
		if err != nil {
			return nil, err
		}
		for _, historicalNode := range chain {
			for _, storedRequest := range []map[string]json.RawMessage{
				{"input": historicalNode.NormalizedInput, "tools": historicalNode.NormalizedTools},
				{"input": historicalNode.NormalizedOutput},
			} {
				encoded, marshalErr := common.Marshal(storedRequest)
				if marshalErr != nil {
					return nil, marshalErr
				}
				historicalFeatures, extractErr := channelcompat.ExtractRequestFeatureSet(channelcompat.ProtocolResponses, encoded)
				if extractErr != nil {
					return nil, fmt.Errorf("invalid stored Responses feature state: %w", extractErr)
				}
				features = channelcompat.MergeRequestFeatureSets(features, historicalFeatures)
			}
		}
		common.SetContextKey(c, constant.ContextKeyRequestFeatureSet, features)
		return &SelectionBinding{
			ChannelID:        node.ChannelID,
			UpstreamProtocol: channelcompat.Protocol(node.UpstreamProtocol),
		}, nil
	case "/v1/messages":
		return resolveMessageSelectionBinding(c, publicModel, body)
	default:
		return nil, nil
	}
}

func PrepareResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, plan channelcompat.ProtocolPlan, request *dto.OpenAIResponsesRequest) error {
	if c == nil || info == nil || request == nil || plan.RequestProtocol != channelcompat.ProtocolResponses {
		return nil
	}
	common.SetContextKey(c, constant.ContextKeyProtocolRequestNormalized, false)
	_, hasManagedParent := common.GetContextKeyType[*ResponseNode](c, constant.ContextKeyProtocolStateParent)
	// The client's original store intent must be read here, before channel
	// adaptors (e.g. Codex) overwrite the upstream store value.
	clientAllowsPersistence := parseResponsesClientStore(request.Store) != clientStoreFalse
	legacyPersistence := model_setting.GetGlobalSettings().ProtocolPolicy == nil && Enabled()
	needsStateProcessing := plan.StateEnabled || hasManagedParent || (legacyPersistence && clientAllowsPersistence)
	if !needsStateProcessing {
		normalized, err := normalizeResponsesRequest(request, plan.UpstreamProtocol, nil)
		if err != nil {
			return err
		}
		common.SetContextKey(c, constant.ContextKeyProtocolRequestNormalized, normalized)
		common.SetContextKey(c, constant.ContextKeyProtocolStatePending, nil)
		common.SetContextKey(c, constant.ContextKeyProtocolStatePublicID, "")
		return nil
	}

	publicID := ensurePublicResponseID(c)
	originalInput := append(json.RawMessage(nil), request.Input...)
	policy := policyForContext(c)
	previousID := strings.TrimSpace(request.PreviousResponseID)
	var parent *ResponseNode
	if previousID != "" {
		if cached, ok := common.GetContextKeyType[*ResponseNode](c, constant.ContextKeyProtocolStateParent); ok && cached != nil {
			parent = cloneResponseNode(cached)
		} else {
			loaded, err := loadResponseNode(c, previousID, info.OriginModelName)
			if err != nil {
				return err
			}
			parent = loaded
			common.SetContextKey(c, constant.ContextKeyProtocolStateParent, parent)
		}
	}
	bridgeManaged := (plan.UpstreamProtocol != "" && plan.RequestProtocol != plan.UpstreamProtocol) ||
		responseNodeUsesBridgeState(parent)
	forceReplay := common.GetContextKeyBool(c, constant.ContextKeyProtocolStateForceReplay)
	canContinueNatively := parent != nil &&
		!forceReplay &&
		plan.UpstreamProtocol == channelcompat.ProtocolResponses &&
		info.ChannelId == parent.ChannelID &&
		parent.UpstreamProtocol == string(channelcompat.ProtocolResponses) &&
		strings.TrimSpace(info.UpstreamModelName) == strings.TrimSpace(parent.UpstreamModel) &&
		parent.UpstreamStored &&
		strings.TrimSpace(parent.UpstreamResponseID) != ""
	replayLimitsApply := bridgeManaged || (parent != nil && !canContinueNatively)
	if replayLimitsApply && len(originalInput) > policy.MaxStateBytes {
		return fmt.Errorf("Responses input exceeds the maximum serialized state size of %d bytes", policy.MaxStateBytes)
	}

	stateReason := "gateway_persistence"
	switch {
	case parent != nil:
		stateReason = "managed_parent"
	case plan.StateEnabled:
		stateReason = "bridge_state"
	}
	pending := &pendingState{
		kind:             pendingResponses,
		stream:           info.IsStream,
		publicID:         publicID,
		publicModel:      info.OriginModelName,
		upstreamModel:    strings.TrimSpace(info.UpstreamModelName),
		channelID:        info.ChannelId,
		requestProtocol:  string(plan.RequestProtocol),
		upstreamProtocol: string(plan.UpstreamProtocol),
		bridgeManaged:    bridgeManaged,
		persistState:     clientAllowsPersistence && plan.StateScope != hostdto.ProtocolStateDisabled,
		stateReason:      stateReason,
		parent:           parent,
		parentResponseID: previousID,
		originalInput:    originalInput,
	}
	historicalTools := make([]json.RawMessage, 0)

	if parent != nil {
		if replayLimitsApply && parent.Turn >= policy.MaxStateTurns {
			return fmt.Errorf("previous_response_id exceeds the maximum conversation length of %d turns", policy.MaxStateTurns)
		}
		if replayLimitsApply && parent.CumulativeStateBytes+len(originalInput) > policy.MaxStateBytes {
			return fmt.Errorf("previous_response_id state exceeds the maximum serialized size of %d bytes", policy.MaxStateBytes)
		}

		if canContinueNatively {
			chain, err := loadResponseHistoryChain(c, parent, bridgeManaged)
			if err != nil {
				return err
			}
			historicalTools = collectResponsesHistoryTools(chain)
			request.PreviousResponseID = parent.UpstreamResponseID
			pending.continuationID = parent.UpstreamResponseID
			pending.usedContinuation = true
		} else {
			replayedInput, replayedTools, err := replayResponsesHistory(c, parent, originalInput, info.ChannelId, plan.UpstreamProtocol, info.UpstreamModelName, replayLimitsApply)
			if err != nil {
				return err
			}
			request.Input = replayedInput
			historicalTools = replayedTools
			request.PreviousResponseID = ""
		}
	}
	normalized, err := normalizeResponsesRequest(request, plan.UpstreamProtocol, historicalTools)
	if err != nil {
		return err
	}
	common.SetContextKey(c, constant.ContextKeyProtocolRequestNormalized, normalized)
	pending.normalizedTools = append(json.RawMessage(nil), request.Tools...)
	if replayLimitsApply && len(pending.originalInput)+len(pending.normalizedTools) > policy.MaxStateBytes {
		return fmt.Errorf("Responses input and tools exceed the maximum serialized state size of %d bytes", policy.MaxStateBytes)
	}

	common.SetContextKey(c, constant.ContextKeyProtocolStatePending, pending)
	return nil
}

func EnableReplayFallback(c *gin.Context, apiError *hosttypes.NewAPIError) bool {
	pending := getPending(c, "")
	if pending == nil || !pending.usedContinuation || common.GetContextKeyBool(c, constant.ContextKeyProtocolStateForceReplay) {
		return false
	}
	if c.Writer != nil && c.Writer.Written() {
		return false
	}
	if !isMissingContinuationError(apiError) {
		return false
	}
	common.SetContextKey(c, constant.ContextKeyProtocolStateForceReplay, true)
	return true
}

// ResetAttempt clears only state produced by the previous upstream attempt.
// Conversation ownership, parent/session bindings, the public response ID, and
// a requested replay fallback remain request-scoped and must survive retries.
func ResetAttempt(c *gin.Context) {
	if c == nil {
		return
	}
	common.SetContextKey(c, constant.ContextKeyProtocolStatePending, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolRequestNormalized, false)
	common.SetContextKey(c, constant.ContextKeyProtocolStreamCompleted, false)
}

// ResetLogicalRequest clears state that belongs to one client request while
// preserving the selected transport plan for a reused connection.
func ResetLogicalRequest(c *gin.Context) {
	if c == nil {
		return
	}
	common.SetContextKey(c, constant.ContextKeyProtocolStateParent, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolStateSession, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolStateBinding, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolStatePending, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolStatePublicID, "")
	common.SetContextKey(c, constant.ContextKeyProtocolStateForceReplay, false)
	common.SetContextKey(c, constant.ContextKeyProtocolRequestNormalized, false)
	common.SetContextKey(c, constant.ContextKeyProtocolResponseStreamState, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolStreamCompleted, false)
	common.SetContextKey(c, constant.ContextKeyProtocolAutoAttempt, nil)
	common.SetContextKey(c, constant.ContextKeyProtocolIncompatibleReason, nil)
	common.SetContextKey(c, constant.ContextKeyRequestFeatureSet, nil)
}

func MarkStreamCompleted(c *gin.Context) {
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyProtocolStreamCompleted, true)
	}
}

func AttemptCompleted(c *gin.Context) bool {
	if c == nil {
		return false
	}
	plan, hasPlan := common.GetContextKeyType[channelcompat.ProtocolPlan](c, constant.ContextKeyProtocolPlan)
	if !hasPlan {
		return true
	}
	if pending := getPending(c, ""); pending != nil && !pending.terminal {
		return false
	}
	return !plan.Features.Stream || common.GetContextKeyBool(c, constant.ContextKeyProtocolStreamCompleted)
}

func Commit(c *gin.Context) error {
	pending := getPending(c, "")
	if pending == nil || !pending.completed {
		return nil
	}
	if c == nil || c.Request == nil {
		return nil
	}
	if pending.stream {
		// Stream completion is marked only after the successful protocol terminal
		// event has been written and flushed. A client context can be canceled in
		// the tiny interval after that delivery; do not discard already-delivered
		// state merely because Commit observes the cancellation later.
		if !common.GetContextKeyBool(c, constant.ContextKeyProtocolStreamCompleted) {
			return nil
		}
	}
	if pending.kind == pendingMessages {
		return commitMessageSession(c, pending)
	}
	if !pending.persistState {
		logger.LogDebug(c, "protocol state not persisted: client_store_false (processing=%s)", pending.stateReason)
		return nil
	}
	if len(pending.normalizedOutput) == 0 && len(pending.streamOutput) > 0 {
		output, err := mergeResponsesStreamOutput(pending, nil)
		if err != nil {
			return err
		}
		pending.normalizedOutput = output
	}
	if len(pending.normalizedOutput) == 0 {
		pending.normalizedOutput = json.RawMessage(`[]`)
	}

	identity := requestIdentity(c)
	turn := 1
	cumulativeBytes := len(pending.originalInput) + len(pending.normalizedOutput) + len(pending.normalizedTools)
	if pending.parent != nil {
		turn = pending.parent.Turn + 1
		cumulativeBytes += pending.parent.CumulativeStateBytes
	}
	policy := policyForContext(c)
	if pending.bridgeManaged && turn > policy.MaxStateTurns {
		return fmt.Errorf("protocol bridge state exceeds %d turns", policy.MaxStateTurns)
	}
	if pending.bridgeManaged && cumulativeBytes > policy.MaxStateBytes {
		return fmt.Errorf("protocol bridge state exceeds %d serialized bytes", policy.MaxStateBytes)
	}

	node := ResponseNode{
		Version:              stateVersion,
		UserID:               identity.userID,
		TokenID:              identity.tokenID,
		PublicResponseID:     pending.publicID,
		ParentResponseID:     pending.parentResponseID,
		ChannelID:            pending.channelID,
		RequestProtocol:      pending.requestProtocol,
		UpstreamProtocol:     pending.upstreamProtocol,
		BridgeManaged:        pending.bridgeManaged,
		UpstreamResponseID:   pending.upstreamResponseID,
		UpstreamStored:       pending.upstreamStored,
		PublicModel:          pending.publicModel,
		UpstreamModel:        pending.upstreamModel,
		NormalizedInput:      append(json.RawMessage(nil), pending.originalInput...),
		NormalizedOutput:     append(json.RawMessage(nil), pending.normalizedOutput...),
		NormalizedTools:      append(json.RawMessage(nil), pending.normalizedTools...),
		Turn:                 turn,
		CumulativeStateBytes: cumulativeBytes,
		CreatedAt:            time.Now().Unix(),
	}
	ttl := time.Duration(policy.StateTTLSeconds) * time.Second
	stateCache, ownerCache, _ := protocolCaches()
	if err := stateCache.SetWithTTL(responseNodeKey(identity, pending.publicID), node, ttl); err != nil {
		return err
	}
	return ownerCache.SetWithTTL(pending.publicID, identity.String(), ttl)
}

func getPending(c *gin.Context, kind pendingKind) *pendingState {
	if c == nil {
		return nil
	}
	pending, ok := common.GetContextKeyType[*pendingState](c, constant.ContextKeyProtocolStatePending)
	if !ok || pending == nil || (kind != "" && pending.kind != kind) {
		return nil
	}
	return pending
}

func protocolCaches() (*cachex.HybridCache[ResponseNode], *cachex.HybridCache[string], *cachex.HybridCache[MessageSession]) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if responseStateCache == nil {
		responseStateCache = cachex.NewHybridCache(cachex.HybridCacheConfig[ResponseNode]{
			Namespace:    stateCacheNamespace,
			Redis:        common.RDB,
			RedisCodec:   responseNodeCodec{},
			RedisEnabled: func() bool { return common.RedisEnabled },
			Memory: func() *hot.HotCache[string, ResponseNode] {
				return hot.NewHotCache[string, ResponseNode](hot.LRU, stateCacheCapacity).Build()
			},
		})
	}
	if responseOwnerCache == nil {
		responseOwnerCache = cachex.NewHybridCache(cachex.HybridCacheConfig[string]{
			Namespace:    ownerCacheNamespace,
			Redis:        common.RDB,
			RedisCodec:   cachex.StringCodec{},
			RedisEnabled: func() bool { return common.RedisEnabled },
			Memory: func() *hot.HotCache[string, string] {
				return hot.NewHotCache[string, string](hot.LRU, stateCacheCapacity).Build()
			},
		})
	}
	if messageStateCache == nil {
		messageStateCache = newMessageStateCache()
	}
	if !common.RedisEnabled && (os.Getenv("NODE_TYPE") != "" || os.Getenv("NODE_NAME") != "") {
		warnNoRedisOnce.Do(func() {
			common.SysError("protocol bridge state is using process-local memory in a multi-node configuration; configure Redis to share continuation state")
		})
	}
	return responseStateCache, responseOwnerCache, messageStateCache
}
