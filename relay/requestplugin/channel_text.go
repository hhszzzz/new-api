package requestplugin

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

const (
	channelTextBodyContextKey     = "request_plugin_channel_text_body"
	channelTextAppliedContextKey  = "request_plugin_channel_text_applied"
	channelTextProtocolContextKey = "request_plugin_channel_text_protocol"
)

func hasChannelTextTransform(settings hostdto.ChannelOtherSettings) bool {
	return len(settings.SensitiveWordsReplace) > 0 || len(settings.SensitivePatternsReplace) > 0
}

// SetChannelTextProtocol records the selected upstream protocol for the fixed
// channel transform boundary. A protocol conversion plan can differ from the
// client's relay format, so the plan is the source of truth for path matching.
func SetChannelTextProtocol(c *gin.Context, protocol relayconvert.Protocol) {
	if c != nil {
		c.Set(channelTextProtocolContextKey, protocol)
	}
}

// ApplyChannelTextTransformForInfo selects the frozen upstream protocol when a
// handler has already prepared a protocol plan, and otherwise uses the relay
// info's final format.
func ApplyChannelTextTransformForInfo(c *gin.Context, info *relaycommon.RelayInfo, body []byte) ([]byte, *types.NewAPIError) {
	protocol := relayconvert.Protocol(info.GetFinalRequestRelayFormat())
	if c != nil {
		if value, exists := c.Get(channelTextProtocolContextKey); exists {
			if selected, ok := value.(relayconvert.Protocol); ok {
				protocol = selected
			}
		}
	}
	return ApplyChannelTextTransform(c, info, body, protocol)
}

// ApplyChannelTextTransform applies the compatibility channel replacement
// settings inside the request pipeline. It is deliberately separate from JS
// effects so administrators can distinguish a fixed channel transform from a
// configurable plugin transform. The transform runs after outbound effects and
// before egress checks inspect the final upstream JSON.
func ApplyChannelTextTransform(c *gin.Context, info *relaycommon.RelayInfo, body []byte, protocol relayconvert.Protocol) ([]byte, *types.NewAPIError) {
	if info == nil || !hasChannelTextTransform(info.ChannelOtherSettings) {
		return body, nil
	}
	if c != nil && c.GetBool(channelTextAppliedContextKey) {
		return body, nil
	}
	transformed, err := relaycommon.ApplyChannelTextTransform(body, protocol, info.ChannelOtherSettings)
	if err != nil {
		if c != nil {
			if errors.Is(err, relaycommon.ErrSensitivePromptBodyTooLarge) {
				TraceCorePolicy(c, StageChannelTextTransform, "failed", "channel_settings", true)
				return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			}
			TraceCorePolicy(c, StageChannelTextTransform, "failed", "channel_settings", true)
		}
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	if c != nil {
		c.Set(channelTextAppliedContextKey, true)
		action := "continued"
		if !bytes.Equal(body, transformed) {
			action = "changed"
		}
		TraceCorePolicy(c, StageChannelTextTransform, action, "channel_settings", false)
	}
	return transformed, nil
}

// rememberChannelTextBody keeps a transformed pass-through body separate from
// the stored client body. Retries and billing continue to read the original
// storage while the upstream receives the transformed copy.
func rememberChannelTextBody(c *gin.Context, body []byte) {
	if c != nil {
		c.Set(channelTextBodyContextKey, append([]byte(nil), body...))
	}
}

// RememberChannelTextBody exposes the owned-body handoff to protocol-specific
// pass-through adapters while keeping storage ownership in this package.
func RememberChannelTextBody(c *gin.Context, body []byte) { rememberChannelTextBody(c, body) }

// PassThroughBody returns the body selected by PassThrough. A transformed
// channel body owns its own closer. Untouched bodies keep the original replay
// storage and its retry behavior.
func PassThroughBody(c *gin.Context, storage common.BodyStorage) (common.ReplayableBody, io.Closer, error) {
	if c != nil {
		if value, exists := c.Get(channelTextBodyContextKey); exists {
			if body, ok := value.([]byte); ok && body != nil {
				return relaycommon.NewOutboundJSONBody(body)
			}
		}
	}
	reader := common.NewReplayableBodyReader(storage)
	return reader, io.NopCloser(reader), nil
}
