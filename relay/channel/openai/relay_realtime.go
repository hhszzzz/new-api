package openai

import (
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// applyRealtimeSessionPrompt composes configured prompt layers into client
// session.update events without rebuilding the event from the partial DTO.
// Realtime events are extensible, so preserving unknown fields is part of the
// protocol contract.
func applyRealtimeSessionPrompt(message []byte, info *relaycommon.RelayInfo, promptApplied *bool) ([]byte, error) {
	if info == nil || promptApplied == nil {
		return message, nil
	}
	eventType := gjson.GetBytes(message, "type")
	if eventType.Type != gjson.String || eventType.String() != dto.RealtimeEventTypeSessionUpdate {
		return message, nil
	}
	session := gjson.GetBytes(message, "session")
	if !session.IsObject() {
		return message, nil
	}

	instructions := session.Get("instructions")
	hasExplicitInstructions := instructions.Raw != ""
	if hasExplicitInstructions && instructions.Type != gjson.String && instructions.Raw != "null" {
		return message, nil
	}
	if !hasExplicitInstructions && *promptApplied {
		return message, nil
	}

	clientPrompt := ""
	if instructions.Type == gjson.String {
		clientPrompt = strings.TrimSpace(instructions.String())
	}
	leadingPrompt := info.SystemPromptPrefix(clientPrompt != "")
	if leadingPrompt == "" {
		// A configured non-overriding channel prompt is intentionally skipped
		// when the client supplied instructions. Still consume the initial
		// update so a later voice-only update cannot replace those instructions.
		if info.SystemPromptPrefix(false) != "" {
			*promptApplied = true
		}
		return message, nil
	}
	if clientPrompt != "" {
		leadingPrompt += "\n" + clientPrompt
	}

	updated, err := sjson.SetBytes(message, "session.instructions", leadingPrompt)
	if err != nil {
		return nil, err
	}
	*promptApplied = true
	return updated, nil
}

func OpenaiRealtimeHandler(c *gin.Context, info *relaycommon.RelayInfo) (*hosttypes.NewAPIError, *dto.RealtimeUsage) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return hosttypes.NewError(fmt.Errorf("invalid websocket connection"), hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry()), nil
	}

	info.IsStream = true
	clientConn := info.ClientWs
	targetConn := info.TargetWs

	clientClosed := make(chan struct{})
	targetClosed := make(chan struct{})
	errChan := make(chan error, 4)
	var handlerErr error

	var readers sync.WaitGroup
	promptApplied := false
	responsePacing := newRealtimeResponsePacing(service.GetUserStreamPacer(c))
	readers.Add(2)
	var usage realtimeUsageTracker

	// The request plugins answer the client and cancel upstream responses
	// from either reader, so each socket takes one writer at a time.
	var clientWriteMu, targetWriteMu sync.Mutex
	writeClient := func(message []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		return helper.WssString(c, clientConn, string(message))
	}
	writeTarget := func(message []byte) error {
		targetWriteMu.Lock()
		defer targetWriteMu.Unlock()
		return helper.WssString(c, targetConn, string(message))
	}
	plugins := requestplugin.NewRealtime(c, info, func(message []byte) {
		clientMessage := message
		var err error
		if info.HasUserModelRoute() {
			clientMessage, err = relaycommon.RedactUserModelRouteJSON(message, info)
			if err != nil {
				select {
				case errChan <- fmt.Errorf("error redacting routed model: %v", err):
				default:
				}
				return
			}
		}
		if err := responsePacing.paceServerEvent(c.Request.Context(), clientMessage, time.Now()); err != nil {
			select {
			case errChan <- fmt.Errorf("error pacing realtime response: %v", err):
			default:
			}
			return
		}
		if err := writeClient(clientMessage); err != nil {
			select {
			case errChan <- fmt.Errorf("error writing to client: %v", err):
			default:
			}
		}
	}, func(message []byte) {
		if err := writeTarget(message); err != nil {
			select {
			case errChan <- fmt.Errorf("error writing to target: %v", err):
			default:
			}
		}
	})
	if plugins != nil {
		// The consume log reads what the plugins did once the session ends.
		defer plugins.Close(info)
	}

	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				errChan <- fmt.Errorf("panic in client reader: %v", r)
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := clientConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						errChan <- fmt.Errorf("error reading from client: %v", err)
						return
					}
					close(clientClosed)
					return
				}
				responsePacing.observeClientEvent(message, time.Now())

				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					errChan <- fmt.Errorf("error unmarshalling message: %v", err)
					return
				}
				if plugins != nil {
					patched, dropped := plugins.ClientEvent(realtimeEvent.Type, message)
					if dropped {
						continue
					}
					if patched != nil {
						message = patched
					}
				}
				upstreamMessage, err := applyRealtimeSessionPrompt(message, info, &promptApplied)
				if err != nil {
					errChan <- fmt.Errorf("error applying realtime system prompt: %v", err)
					return
				}
				if info.HasUserModelRoute() {
					upstreamMessage, err = relaycommon.RewriteUserModelRouteRequestJSON(upstreamMessage, info.SelectionModelName())
					if err != nil {
						errChan <- fmt.Errorf("error rewriting routed model: %v", err)
						return
					}
				}
				realtimeEvent = &dto.RealtimeEvent{}
				if err = common.Unmarshal(upstreamMessage, realtimeEvent); err != nil {
					errChan <- fmt.Errorf("error unmarshalling message: %v", err)
					return
				}
				if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdate && realtimeEvent.Session != nil && realtimeEvent.Session.Tools != nil {
					info.RealtimeTools = realtimeEvent.Session.Tools
				}
				textToken, audioToken, countErr := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
				if countErr != nil {
					errChan <- fmt.Errorf("error counting text token: %w", countErr)
					return
				}
				logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
				usage.record(textToken, audioToken, true)

				err = writeTarget(upstreamMessage)
				if err != nil {
					errChan <- fmt.Errorf("error writing to target: %v", err)
					return
				}

			}
		}
	})

	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				errChan <- fmt.Errorf("panic in target reader: %v", r)
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := targetConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						errChan <- fmt.Errorf("error reading from target: %v", err)
						return
					}
					close(targetClosed)
					return
				}
				info.SetFirstResponseTime()
				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					errChan <- fmt.Errorf("error unmarshalling message: %v", err)
					return
				}

				quota := 0
				if realtimeEvent.Type == dto.RealtimeEventTypeResponseDone {
					var realtimeUsage *dto.RealtimeUsage
					if realtimeEvent.Response != nil {
						realtimeUsage = realtimeEvent.Response.Usage
					}
					if realtimeUsage == nil {
						textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
						if err != nil {
							errChan <- fmt.Errorf("error counting text token: %v", err)
							return
						}
						info.IsFirstRequest = false
						usage.record(textToken, audioToken, true)
					}
					quota, err = usage.chargeResponse(c, info, realtimeUsage)
					if err != nil {
						errChan <- hosttypes.NewError(fmt.Errorf("error consume usage: %w", err), hosttypes.ErrorCodePreConsumeTokenQuotaFailed, hosttypes.ErrOptionWithSkipRetry())
						return
					}
				} else if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdated || realtimeEvent.Type == dto.RealtimeEventTypeSessionCreated {
					realtimeSession := realtimeEvent.Session
					if realtimeSession != nil {
						// update audio format
						info.InputAudioFormat = common.GetStringIfEmpty(realtimeSession.InputAudioFormat, info.InputAudioFormat)
						info.OutputAudioFormat = common.GetStringIfEmpty(realtimeSession.OutputAudioFormat, info.OutputAudioFormat)
					}
				} else {
					textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
					if err != nil {
						errChan <- fmt.Errorf("error counting text token: %v", err)
						return
					}
					logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
					usage.record(textToken, audioToken, false)
				}

				if plugins != nil {
					var responseUsage *dto.RealtimeUsage
					if realtimeEvent.Response != nil {
						responseUsage = realtimeEvent.Response.Usage
					}
					plugins.ServerEvent(realtimeEvent.Type, message, responseUsage, quota)
				} else {
					clientMessage := message
					if info.HasUserModelRoute() {
						clientMessage, err = relaycommon.RedactUserModelRouteJSON(message, info)
						if err != nil {
							errChan <- fmt.Errorf("error redacting routed model: %v", err)
							return
						}
					}
					if err := responsePacing.paceServerEvent(c.Request.Context(), clientMessage, time.Now()); err != nil {
						errChan <- fmt.Errorf("error pacing realtime response: %v", err)
						return
					}
					err = writeClient(clientMessage)
				}
				if err != nil {
					errChan <- fmt.Errorf("error writing to client: %v", err)
					return
				}

			}
		}
	})

	select {
	case <-clientClosed:
	case <-targetClosed:
	case err := <-errChan:
		handlerErr = err
		logger.LogError(c, "realtime error: "+err.Error())
	case <-c.Done():
	}

	_ = clientConn.Close()
	_ = targetConn.Close()
	readers.Wait()

	if handlerErr != nil {
		return hosttypes.NewError(handlerErr, hosttypes.ErrorCodeBadResponse, hosttypes.ErrOptionWithSkipRetry()), nil
	}

	finalUsage, err := usage.finish(c, info)
	if err != nil {
		return hosttypes.NewError(fmt.Errorf("error consume final realtime usage: %w", err), hosttypes.ErrorCodePreConsumeTokenQuotaFailed, hosttypes.ErrOptionWithSkipRetry()), nil
	}
	return nil, finalUsage
}

// The client can disconnect while response.done is charging on the upstream
// reader. Finish must observe the outcome before it decides whether to retry.
type realtimeUsageTracker struct {
	mu      sync.Mutex
	closed  bool
	local   dto.RealtimeUsage
	total   dto.RealtimeUsage
	pending *dto.RealtimeUsage
}

func (u *realtimeUsageTracker) record(text, audio int, input bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	u.local.TotalTokens += text + audio
	if input {
		u.local.InputTokens += text + audio
		u.local.InputTokenDetails.TextTokens += text
		u.local.InputTokenDetails.AudioTokens += audio
	} else {
		u.local.OutputTokens += text + audio
		u.local.OutputTokenDetails.TextTokens += text
		u.local.OutputTokenDetails.AudioTokens += audio
	}
}

func (u *realtimeUsageTracker) chargeResponse(c *gin.Context, info *relaycommon.RelayInfo, reported *dto.RealtimeUsage) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return 0, nil
	}
	if reported == nil {
		local := u.local
		reported = &local
	}
	u.local = dto.RealtimeUsage{}
	quota, err := preConsumeUsage(c, info, reported, &u.total)
	if err != nil && !info.RealtimeCommitUnknown {
		u.pending = reported
	}
	return quota, err
}

func (u *realtimeUsageTracker) finish(c *gin.Context, info *relaycommon.RelayInfo) (*dto.RealtimeUsage, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return &u.total, nil
	}
	u.closed = true
	if info.RealtimeCommitUnknown {
		return &u.total, nil
	}
	if u.pending != nil {
		// Retry the response charge after restoring the durable quota path.
		if _, err := preConsumeUsage(c, info, u.pending, &u.total); err != nil {
			return &u.total, err
		}
	}
	if u.local.TotalTokens != 0 && !info.RealtimeCommitUnknown {
		if _, err := preConsumeUsage(c, info, &u.local, &u.total); err != nil {
			return &u.total, err
		}
	}
	return &u.total, nil
}

func preConsumeUsage(ctx *gin.Context, info *relaycommon.RelayInfo, usage *dto.RealtimeUsage, totalUsage *dto.RealtimeUsage) (int, error) {
	if usage == nil || totalUsage == nil {
		return 0, fmt.Errorf("invalid usage pointer")
	}

	nextTotal := *totalUsage
	nextTotal.TotalTokens += usage.TotalTokens
	nextTotal.InputTokens += usage.InputTokens
	nextTotal.OutputTokens += usage.OutputTokens
	nextTotal.InputTokenDetails.CachedTokens += usage.InputTokenDetails.CachedTokens
	nextTotal.InputTokenDetails.TextTokens += usage.InputTokenDetails.TextTokens
	nextTotal.InputTokenDetails.AudioTokens += usage.InputTokenDetails.AudioTokens
	nextTotal.OutputTokenDetails.TextTokens += usage.OutputTokenDetails.TextTokens
	nextTotal.OutputTokenDetails.AudioTokens += usage.OutputTokenDetails.AudioTokens
	previousQuota := 0
	if info.Billing != nil {
		previousQuota = info.Billing.GetPreConsumedQuota()
	}
	if err := service.PreWssConsumeQuota(ctx, info, usage); err != nil {
		return 0, err
	}
	*totalUsage = nextTotal
	if info.Billing == nil {
		return 0, nil
	}
	return max(info.Billing.GetPreConsumedQuota()-previousQuota, 0), nil
}
