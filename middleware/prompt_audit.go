package middleware

import (
	"errors"
	hosttypes "github.com/QuantumNous/new-api/types"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/requestmedia"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	relaydto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"

	"github.com/gin-gonic/gin"
)

// inspectPromptBeforeDistribution runs after authentication, request-rate
// limiting, and channel selection, but before the relay handler, so it can read
// the selected channel's settings while no prompt has reached the upstream
// provider yet. It returns false after writing and aborting a rejected request.
func inspectPromptBeforeDistribution(c *gin.Context, modelRequest *ModelRequest) (func(), bool) {
	if c == nil || c.Request == nil {
		return nil, true
	}
	pluginSubmission := c.GetString("expected_task_plugin_key") != ""
	if c.Request.Method != http.MethodPost && !pluginSubmission {
		return nil, true
	}
	configured := prompt_audit_setting.GetSetting()
	modelName := ""
	if modelRequest != nil {
		modelName = modelRequest.Model
	}
	if modelName == "" {
		modelName = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}
	recordAll := service.PromptAuditRecordAllEnabled(c, modelName)
	enforcing := service.PromptAuditEnforcesInputForModel(c, modelName)
	if !enforcing && !recordAll {
		return nil, true
	}
	format, taskRequest, supported := promptAuditRequestKind(c.Request.URL.Path)
	if !supported && pluginSubmission {
		format, taskRequest, supported = types.RelayFormatTask, true, true
	}
	if !supported {
		return nil, true
	}
	rawRequestBody, bodyErr := capturePromptAuditRawRequestBody(c)
	if bodyErr != nil && enforcing {
		abortPromptAuditInputError(c, bodyErr, taskRequest)
		return nil, false
	}
	if bodyErr == nil {
		c.Set(service.PromptAuditRawRequestBodyContextKey, rawRequestBody)
	}

	var (
		snapshot           relaydto.PromptAuditSnapshot
		isStream           bool
		coverageIncomplete bool
	)
	if taskRequest {
		extracted, requestModel, err := service.ExtractTaskPromptAuditSnapshot(c)
		if err != nil {
			// Recording everything must not turn a request no gate is enforcing
			// into one the gateway refuses: it would have been served without the
			// audit enabled, so it is served now and left unrecorded.
			if !enforcing {
				return nil, true
			}
			abortPromptAuditInputError(c, err, true)
			return nil, false
		}
		snapshot = extracted
		if requestModel != "" {
			modelName = requestModel
		}
		format = types.RelayFormatTask
	} else {
		request, err := helper.GetAndValidateRequest(c, format)
		if err != nil {
			if !enforcing {
				return nil, true
			}
			abortPromptAuditInputError(c, err, false)
			return nil, false
		}
		common.SetContextKey(c, constant.ContextKeyValidatedRelayRequest, request)
		snapshot = relaydto.PromptAuditSnapshotOf(request)
		isStream = request.IsStream(c.Request)
		if responses, ok := request.(*relaydto.OpenAIResponsesRequest); ok {
			coverageIncomplete = strings.TrimSpace(responses.PreviousResponseID) != ""
		}
	}

	cleanup, allowed := beginPromptAuditUserRateLimit(c, format, taskRequest, modelName, isStream)
	if !allowed {
		return cleanup, false
	}

	auditRequest := service.PromptAuditRequest{
		Snapshot:           snapshot,
		RawRequestBody:     rawRequestBody,
		Protocol:           string(format),
		Model:              modelName,
		Stage:              "pre_distribution",
		CoverageIncomplete: coverageIncomplete,
		Stream:             isStream,
		// Anthropic's token counter generates nothing, but it still forwards the
		// whole prompt to the upstream account, so listed words are refused there
		// too. The model audit is left to the request that generates from the
		// text: counts arrive on every step of an agent run, and auditing each one
		// turned the audit node's own rate limit into refused counts.
		WordlistOnly: strings.HasPrefix(c.Request.URL.Path, "/v1/messages/count_tokens"),
	}
	service.ApplyPromptAuditPluginScopes(c, &auditRequest)
	if auditRequest.SkipModelAudit && auditRequest.SkipWordlists && !recordAll {
		common.SetContextKey(c, constant.ContextKeyPromptAuditChecked, true)
		requestplugin.TraceCorePolicy(c, requestplugin.StagePromptAudit, "allowed", "prompt_audit", false)
		return cleanup, true
	}
	if !taskRequest && (configured.InspectAttachments || configured.InspectImages) {
		enrichPromptAuditMedia(c, configured, &auditRequest)
	}
	result, apiErr := service.InspectPrompt(c, auditRequest)
	if apiErr != nil {
		requestplugin.TraceCorePolicy(c, requestplugin.StagePromptAudit, "blocked", "prompt_audit", true)
		service.RecordPromptAuditError(c, result, apiErr, modelName, isStream)
		abortPromptAuditRequest(c, apiErr, taskRequest)
		return cleanup, false
	}
	if result.AuditID == 0 && !auditRequest.WordlistOnly {
		// No gate read this request. With recording on, the gateway still keeps
		// the record of what passed through it — but only once a channel admits
		// the request: the relay commits it right before forwarding.
		service.DeferPromptAuditStored(c, auditRequest)
	}
	common.SetContextKey(c, constant.ContextKeyPromptAuditChecked, true)
	requestplugin.TraceCorePolicy(c, requestplugin.StagePromptAudit, "allowed", "prompt_audit", false)
	return cleanup, true
}

func capturePromptAuditRawRequestBody(c *gin.Context) ([]byte, error) {
	seeker, err := common.GetRequestBody(c)
	if err != nil {
		return nil, err
	}
	reader, ok := seeker.(io.Reader)
	if !ok {
		return nil, errors.New("request body storage is unreadable")
	}
	body, readErr := io.ReadAll(io.LimitReader(reader, requestmedia.DefaultMaxScanBodyBytes+1))
	_, seekErr := seeker.Seek(0, io.SeekStart)
	if readErr != nil {
		return nil, errors.Join(readErr, seekErr)
	}
	if seekErr != nil {
		return nil, seekErr
	}
	if len(body) > requestmedia.DefaultMaxScanBodyBytes {
		return nil, nil
	}
	return body, nil
}

// ReinspectRelayPromptAfterRequestProcessing checks a relay body again only
// when request-processing hooks changed its normalized prompt content.
func ReinspectRelayPromptAfterRequestProcessing(c *gin.Context, format types.RelayFormat, modelName string, request relaydto.Request) *hosttypes.NewAPIError {
	if c == nil || c.Request == nil || request == nil ||
		!common.GetContextKeyBool(c, constant.ContextKeyPromptAuditChecked) {
		return nil
	}
	auditRequest := service.PromptAuditRequest{
		Snapshot: relaydto.PromptAuditSnapshotOf(request), Protocol: string(format), Model: modelName,
		Stage: "request_processing", Stream: request.IsStream(c.Request),
		WordlistOnly: strings.HasPrefix(c.Request.URL.Path, "/v1/messages/count_tokens"),
	}
	if responses, ok := request.(*relaydto.OpenAIResponsesRequest); ok {
		auditRequest.CoverageIncomplete = strings.TrimSpace(responses.PreviousResponseID) != ""
	}
	configured := prompt_audit_setting.GetSetting()
	if configured.InspectAttachments || configured.InspectImages {
		enrichPromptAuditMedia(c, configured, &auditRequest)
	}
	return service.ReinspectPromptAfterRequestProcessing(c, auditRequest)
}

func enrichPromptAuditMedia(c *gin.Context, configured prompt_audit_setting.PromptAuditSetting, auditRequest *service.PromptAuditRequest) {
	if c == nil || c.Request == nil || auditRequest == nil {
		if auditRequest != nil {
			auditRequest.MediaCoverageIncomplete = true
		}
		return
	}
	seeker, err := common.GetRequestBody(c)
	if err != nil || seeker == nil {
		auditRequest.MediaCoverageIncomplete = true
		return
	}
	reader, ok := seeker.(io.Reader)
	if !ok {
		auditRequest.MediaCoverageIncomplete = true
		return
	}
	body, err := io.ReadAll(io.LimitReader(reader, requestmedia.DefaultMaxScanBodyBytes+1))
	_, seekErr := seeker.Seek(0, io.SeekStart)
	if err != nil || seekErr != nil || len(body) > requestmedia.DefaultMaxScanBodyBytes {
		auditRequest.MediaCoverageIncomplete = true
		return
	}
	if len(body) == 0 {
		return
	}
	extractImages := configured.InspectImages &&
		configured.Mode == prompt_audit_setting.ModeBlocking
	mediaResult := requestmedia.ExtractRequestMedia(c.Request.Context(), body, requestmedia.Options{
		ExtractDocuments: configured.InspectAttachments,
		ExtractImages:    extractImages,
		LatestTurnOnly:   configured.BlockingLatestTurnOnly && configured.Mode == prompt_audit_setting.ModeBlocking,
	})
	auditRequest.MediaCoverageIncomplete = auditRequest.MediaCoverageIncomplete || mediaResult.CoverageIncomplete
	if extractImages && len(mediaResult.Images) > 0 && !configured.HasEnabledModerationInputEndpoint() {
		auditRequest.MediaCoverageIncomplete = true
	}
	if len(mediaResult.Images) > 0 {
		auditRequest.Images = mediaResult.Images
	}
	for _, doc := range mediaResult.Documents {
		if strings.TrimSpace(doc.Text) == "" {
			continue
		}
		auditRequest.Snapshot.Segments = append(auditRequest.Snapshot.Segments, relaydto.PromptAuditSegment{
			Role:  "user",
			Scope: relaydto.PromptScopeUser,
			User:  true,
			Text:  doc.Text,
		})
	}
}

func beginPromptAuditUserRateLimit(c *gin.Context, format types.RelayFormat, taskRequest bool, modelName string, isStream bool) (func(), bool) {
	if taskRequest || !promptAuditUsesUserRateLimit(c.Request.URL.Path, format) {
		return nil, true
	}
	policy := service.UserRateLimitPolicyFromContext(c)
	waitOptions := service.UserConcurrencyWaitOptions{}
	// Do not start SSE while waiting here: inspection may still reject with an
	// HTTP error. Heartbeats become safe only after the admission decision.
	guard, apiErr := service.BeginUserRequestRateLimit(c, policy, modelName, waitOptions)
	if apiErr != nil {
		abortPromptAuditRequest(c, apiErr, false)
		return nil, false
	}
	common.SetContextKey(c, constant.ContextKeyUserRateLimitApplied, true)
	if isStream && guard.Pacer != nil {
		service.InstallUserStreamPacer(c, guard.Pacer)
	}
	return func() {
		if isStream && guard.Pacer != nil {
			service.InstallUserStreamPacer(c, nil)
		}
		guard.Release()
	}, true
}

func promptAuditUsesUserRateLimit(path string, format types.RelayFormat) bool {
	path = strings.ToLower(path)
	switch format {
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		return true
	case types.RelayFormatClaude:
		return strings.HasSuffix(path, "/messages")
	case types.RelayFormatGemini:
		return strings.HasSuffix(path, ":generatecontent") || strings.HasSuffix(path, ":streamgeneratecontent")
	case types.RelayFormatOpenAI:
		return strings.HasPrefix(path, "/v1/chat/completions") || strings.HasPrefix(path, "/v1/completions")
	default:
		return false
	}
}

func promptAuditRequestKind(path string) (types.RelayFormat, bool, bool) {
	path = strings.TrimSpace(path)
	switch {
	case strings.HasPrefix(path, "/v1/tasks/"),
		strings.HasPrefix(path, "/suno/submit/"),
		strings.HasPrefix(path, "/v1/video/generations"),
		strings.HasPrefix(path, "/v1/videos"),
		strings.HasPrefix(path, "/kling/v1/videos/"),
		strings.HasPrefix(path, "/jimeng"):
		return types.RelayFormatTask, true, true
	case strings.Contains(path, "/mj/submit/") || strings.HasPrefix(path, "/mj/submit/"):
		return types.RelayFormatTask, true, true
	case strings.HasPrefix(path, "/pg/chat/completions"):
		return types.RelayFormatOpenAI, false, true
	case strings.HasPrefix(path, "/v1/messages"):
		return types.RelayFormatClaude, false, true
	case strings.HasPrefix(path, "/v1/responses/compact"):
		return types.RelayFormatOpenAIResponsesCompaction, false, true
	case strings.HasPrefix(path, "/v1/responses"):
		return types.RelayFormatOpenAIResponses, false, true
	case strings.HasPrefix(path, "/v1/alpha/search"):
		return types.RelayFormatOpenAIAlphaSearch, false, true
	case strings.HasPrefix(path, "/v1/tools/search"), strings.HasPrefix(path, "/v1/tools/fetch"):
		return types.RelayFormatDeepSeekTools, false, true
	case strings.HasPrefix(path, "/v1/images/"), strings.HasPrefix(path, "/v1/edits"):
		return types.RelayFormatOpenAIImage, false, true
	case strings.HasPrefix(path, "/v1/audio/"):
		return types.RelayFormatOpenAIAudio, false, true
	case strings.HasPrefix(path, "/v1/rerank"):
		return types.RelayFormatRerank, false, true
	case strings.HasPrefix(path, "/v1/embeddings"):
		return types.RelayFormatEmbedding, false, true
	case strings.HasPrefix(path, "/v1beta/models/"),
		strings.HasPrefix(path, "/v1/models/"),
		strings.HasPrefix(path, "/v1/engines/"):
		return types.RelayFormatGemini, false, true
	case strings.HasPrefix(path, "/v1/chat/completions"),
		strings.HasPrefix(path, "/v1/completions"),
		strings.HasPrefix(path, "/v1/moderations"):
		return types.RelayFormatOpenAI, false, true
	default:
		return types.RelayFormat(""), false, false
	}
}

func abortPromptAuditInputError(c *gin.Context, err error, taskRequest bool) {
	statusCode := http.StatusBadRequest
	if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
		statusCode = http.StatusRequestEntityTooLarge
	}
	apiErr := hosttypes.NewErrorWithStatusCode(
		errors.New("invalid request"),
		hosttypes.ErrorCodeInvalidRequest,
		statusCode,
		hosttypes.ErrOptionWithSkipRetry(),
	)
	abortPromptAuditRequest(c, apiErr, taskRequest)
}

func abortPromptAuditRequest(c *gin.Context, apiErr *hosttypes.NewAPIError, taskRequest bool) {
	if apiErr == nil {
		return
	}
	if taskRequest {
		taskErr := service.TaskErrorFromAPIError(apiErr)
		c.AbortWithStatusJSON(taskErr.StatusCode, taskErr)
		return
	}
	abortWithProtocolMessage(c, apiErr.StatusCode, apiErr.Err.Error(), apiErr.GetErrorCode())
}
