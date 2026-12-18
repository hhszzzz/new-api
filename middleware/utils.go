package middleware

import (
	"fmt"
	hosttypes "github.com/QuantumNous/new-api/types"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func abortWithOpenAiMessage(c *gin.Context, statusCode int, message string, code ...hosttypes.ErrorCode) {
	codeStr := ""
	if len(code) > 0 {
		codeStr = string(code[0])
	}
	userId := c.GetInt("id")
	if _, preparedPluginRoute := c.Get(pluginruntime.ContextKeyRouteRequest); !preparedPluginRoute || !RespondTaskPluginError(c, &dto.TaskError{
		Code:       codeStr,
		Message:    message,
		StatusCode: statusCode,
	}) {
		c.JSON(statusCode, gin.H{
			"error": gin.H{
				"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
				"type":    "new_api_error",
				"code":    codeStr,
			},
		})
	}
	c.Abort()
	logger.LogError(c.Request.Context(), common.LogText("user %d | %s", userId, message))
}

// abortTokenAuthMessage aborts a TokenAuth 401/403 failure first, then lets a
// uniquely owned native task route with meta.earlyNativeError customize only
// the JSON response body while keeping the host's HTTP status.
func abortTokenAuthMessage(c *gin.Context, statusCode int, message string, code ...hosttypes.ErrorCode) {
	userId := c.GetInt("id")
	c.Abort()
	if respondEarlyNativeAuthError(c, statusCode) {
		logger.LogError(c.Request.Context(), common.LogText("user %d | %s", userId, message))
		return
	}
	// Authentication failures on native plugin routes use the early native
	// presenter only when its opt-in and route ownership checks pass. Fall back
	// through the protocol-aware host formatter so shared routes and host-owned
	// protocols retain their established error envelope.
	abortWithProtocolMessage(c, statusCode, message, code...)
}

// invalidRequestStatus is the status of a request whose body could not be
// read or parsed: 413 when the body exceeds MAX_REQUEST_BODY_MB, else 400.
func invalidRequestStatus(err error) int {
	if common.IsRequestBodyTooLargeError(err) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func abortWithProtocolMessage(c *gin.Context, statusCode int, message string, code ...hosttypes.ErrorCode) {
	if c == nil || c.Request == nil || !strings.HasPrefix(c.Request.URL.Path, "/v1/messages") {
		abortWithOpenAiMessage(c, statusCode, message, code...)
		return
	}
	message = common.MessageWithRequestId(message, c.GetString(common.RequestIdKey))
	c.JSON(statusCode, gin.H{
		"type": "error",
		"error": gin.H{
			"type":    types.ClaudeErrorTypeForStatus(statusCode),
			"message": message,
		},
	})
	c.Abort()
	logger.LogError(c.Request.Context(), fmt.Sprintf("user %d | %s", c.GetInt("id"), message))
}

func abortWithMidjourneyMessage(c *gin.Context, statusCode int, code int, description string) {
	c.JSON(statusCode, gin.H{
		"description": common.PublicErrorText(description),
		"type":        "new_api_error",
		"code":        code,
	})
	c.Abort()
	logger.LogError(c.Request.Context(), description)
}
