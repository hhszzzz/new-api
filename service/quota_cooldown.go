package service

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

const quotaCooldownAppliedContextKey = "quota_cooldown_applied"

type quotaCooldownAttemptResult struct {
	channelID int
	err       *types.NewAPIError
	applied   bool
}

var hardQuotaErrorPhrases = []string{
	"daily limit reached",
	"daily limit exceeded",
	"daily quota reached",
	"daily quota exceeded",
	"daily quota exhausted",
	"daily free limit reached",
	"daily free limit exceeded",
	"free model daily limit reached",
	"free model daily limit exceeded",
	"reached your daily request limit",
	"exceeded your daily request limit",
	"request limit per day reached",
	"request limit per day exceeded",
	"exceeded the number of requests allowed for today",
	"api key limit reached",
	"api key limit exceeded",
	"api-key limit reached",
	"api-key limit exceeded",
	"limit resets at",
	"exceeded your current quota",
	"quota exhausted",
	"quota has been exhausted",
	"quota exceeded",
	"quota reached",
	"usage limit reached",
}

var quotaModelMarker = regexp.MustCompile(`(?i)(?:limit reached|quota exhausted|quota exceeded)[:：]\s*([^\s,]+(?:/[^\s,]+)?)(?:\s+allows|\s+has|\s+for)`)

func IsHardQuotaExhaustion(err *types.NewAPIError, settings *hostdto.ChannelQuotaCooldown) bool {
	if err == nil || err.StatusCode != http.StatusTooManyRequests && err.StatusCode != http.StatusForbidden && err.StatusCode != http.StatusPaymentRequired {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, phrase := range hardQuotaErrorPhrases {
		if strings.Contains(message, phrase) {
			return true
		}
	}
	if settings == nil {
		return false
	}
	for _, phrase := range settings.MatchPhrases {
		phrase = strings.ToLower(strings.TrimSpace(phrase))
		if phrase != "" && strings.Contains(message, phrase) {
			return true
		}
	}
	return false
}

// ApplyQuotaCooldown records only clear upstream quota exhaustion. It returns
// true when the request must stop retrying this hard-quota failure.
func ApplyQuotaCooldown(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, info *relaycommon.RelayInfo) bool {
	if c != nil {
		if value, ok := c.Get(quotaCooldownAppliedContextKey); ok {
			if result, valid := value.(quotaCooldownAttemptResult); valid && result.channelID == channelError.ChannelId && result.err == err {
				return result.applied
			}
		}
	}
	applied := applyQuotaCooldown(c, channelError, err, info)
	if c != nil {
		c.Set(quotaCooldownAppliedContextKey, quotaCooldownAttemptResult{channelID: channelError.ChannelId, err: err, applied: applied})
	}
	return applied
}

func applyQuotaCooldown(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, info *relaycommon.RelayInfo) bool {
	channel, loadErr := model.GetChannelById(channelError.ChannelId, false)
	if loadErr != nil || channel == nil {
		return false
	}
	settings := channel.GetOtherSettings().QuotaCooldown
	if settings == nil || !settings.Enabled || !IsHardQuotaExhaustion(err, settings) {
		return false
	}
	publicModel, upstreamModel, credential := "", "", channelError.UsingKey
	if info != nil {
		publicModel = info.OriginModelName
		if info.ChannelMeta != nil {
			upstreamModel = info.ChannelMeta.UpstreamModelName
			if credential == "" {
				credential = info.ChannelMeta.ApiKey
			}
		}
	}
	if c != nil {
		if publicModel == "" {
			publicModel = c.GetString("original_model")
		}
	}
	message := strings.ToLower(err.Error())
	modelIdentified := containsModelIdentifier(message, upstreamModel)
	if !modelIdentified && containsModelIdentifier(message, publicModel) {
		modelIdentified = true
		upstreamModel = publicModel
	}
	if !modelIdentified {
		if matches := quotaModelMarker.FindStringSubmatch(err.Error()); len(matches) == 2 {
			upstreamModel = strings.TrimSpace(matches[1])
			modelIdentified = upstreamModel != ""
		}
	}
	if publicModel == "" && modelIdentified {
		publicModel = upstreamModel
	}
	credentialIdentified := credential != "" && hasCredentialSpecificQuotaMarker(message)
	scope := hostdto.ChannelQuotaCooldownScopeChannel
	switch {
	case modelIdentified && credentialIdentified:
		scope = hostdto.ChannelQuotaCooldownScopeModelCredential
	case modelIdentified:
		scope = hostdto.ChannelQuotaCooldownScopeModel
	case credentialIdentified:
		scope = hostdto.ChannelQuotaCooldownScopeCredential
	}

	now := time.Now()
	until := quotaCooldownUntil(settings, upstreamQuotaResetHeaders(c), now)
	state := hostdto.ChannelQuotaCooldownState{
		Scope: scope, Model: strings.TrimSpace(publicModel),
		UpstreamModel: strings.TrimSpace(upstreamModel), Until: until, Reason: "Upstream quota exhausted",
	}
	if scope == hostdto.ChannelQuotaCooldownScopeCredential || scope == hostdto.ChannelQuotaCooldownScopeModelCredential {
		state.CredentialFingerprint = model.ChannelCredentialFingerprint(credential)
	}
	if _, err := model.AddChannelQuotaCooldown(channel.Id, state); err != nil {
		common.SysLog(common.LogText("failed to record channel quota cooldown: channel_id=%d, error=%v", channel.Id, err))
		return false
	}
	common.SysLog(common.LogText("channel quota cooldown applied: channel_id=%d, scope=%s, model=%q, until=%d", channel.Id, scope, common.LocalLogPreview(publicModel), until))
	return true
}

func containsModelIdentifier(message string, modelName string) bool {
	message = strings.ToLower(message)
	modelName = strings.ToLower(strings.TrimSpace(modelName))
	if modelName == "" {
		return false
	}
	for offset := 0; offset <= len(message)-len(modelName); {
		index := strings.Index(message[offset:], modelName)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(modelName)
		if (start == 0 || !isModelIdentifierByte(message[start-1])) &&
			(end == len(message) || !isModelIdentifierByte(message[end])) {
			return true
		}
		offset = start + 1
	}
	return false
}

func isModelIdentifierByte(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= '0' && value <= '9' ||
		value == '_' || value == '-' || value == '.' || value == '/' || value == ':' || value == '@'
}

func hasCredentialSpecificQuotaMarker(message string) bool {
	for _, marker := range []string{"api key limit", "api-key limit", "key-specific quota", "credential-specific quota"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func quotaCooldownUntil(settings *hostdto.ChannelQuotaCooldown, upstreamHeaders map[string]string, now time.Time) int64 {
	fallbackSeconds := settings.FallbackDurationSeconds
	if fallbackSeconds < 1 {
		fallbackSeconds = settings.DurationSeconds
	}
	if fallbackSeconds < 1 {
		fallbackSeconds = 24 * 60 * 60
	}
	switch settings.Mode {
	case hostdto.ChannelQuotaCooldownModeFixed:
		return now.Add(time.Duration(settings.DurationSeconds) * time.Second).Unix()
	case hostdto.ChannelQuotaCooldownModeDaily:
		location, err := time.LoadLocation(settings.Timezone)
		if err != nil {
			location = time.UTC
		}
		parts := strings.Split(settings.DailyResetTime, ":")
		if len(parts) == 2 {
			hour, hourErr := strconv.Atoi(parts[0])
			minute, minuteErr := strconv.Atoi(parts[1])
			if hourErr == nil && minuteErr == nil && hour >= 0 && hour <= 23 && minute >= 0 && minute <= 59 {
				localNow := now.In(location)
				reset := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, location)
				if !reset.After(localNow) {
					reset = reset.AddDate(0, 0, 1)
				}
				return reset.Unix()
			}
		}
		return now.Add(time.Duration(fallbackSeconds) * time.Second).Unix()
	case hostdto.ChannelQuotaCooldownModeUpstream:
		if reset, ok := parseUpstreamQuotaReset(upstreamHeaders, now); ok {
			return reset.Unix()
		}
		return now.Add(time.Duration(fallbackSeconds) * time.Second).Unix()
	default:
		return now.Add(time.Duration(fallbackSeconds) * time.Second).Unix()
	}
}

func parseUpstreamQuotaReset(headers map[string]string, now time.Time) (time.Time, bool) {
	latestAllowed := now.Add(30 * 24 * time.Hour)
	for _, key := range []string{"x-ratelimit-reset-requests", "anthropic-ratelimit-requests-reset", "x-ratelimit-reset", "ratelimit-reset", "retry-after"} {
		value := strings.TrimSpace(headers[key])
		if value == "" {
			continue
		}
		if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
			if key == "retry-after" {
				if seconds > 0 && seconds <= 30*24*60*60 {
					return now.Add(time.Duration(seconds) * time.Second), true
				}
				continue
			}
			if resetAt := time.Unix(seconds, 0); seconds > now.Unix() && !resetAt.After(latestAllowed) {
				return resetAt, true
			}
			if seconds > 0 && seconds <= 30*24*60*60 {
				return now.Add(time.Duration(seconds) * time.Second), true
			}
		}
		if resetAt, err := http.ParseTime(value); err == nil && resetAt.After(now) && !resetAt.After(latestAllowed) {
			return resetAt, true
		}
		if resetAt, err := time.Parse(time.RFC3339, value); err == nil && resetAt.After(now) && !resetAt.After(latestAllowed) {
			return resetAt, true
		}
		if duration, err := time.ParseDuration(value); err == nil && duration > 0 && duration <= 30*24*time.Hour {
			return now.Add(duration), true
		}
	}
	return time.Time{}, false
}

func upstreamQuotaResetHeaders(c *gin.Context) map[string]string {
	if c == nil {
		return nil
	}
	value, ok := c.Get("upstream_quota_reset_headers")
	if !ok {
		return nil
	}
	headers, _ := value.(map[string]string)
	return headers
}

func QuotaCooldownApplied(c *gin.Context, err *types.NewAPIError) bool {
	if c == nil || err == nil {
		return false
	}
	value, ok := c.Get(quotaCooldownAppliedContextKey)
	if !ok {
		return false
	}
	result, ok := value.(quotaCooldownAttemptResult)
	return ok && result.err == err && result.applied
}

func clearQuotaCooldownAttempt(c *gin.Context, err *types.NewAPIError) {
	if c == nil || err == nil {
		return
	}
	value, ok := c.Get(quotaCooldownAppliedContextKey)
	if !ok {
		return
	}
	result, ok := value.(quotaCooldownAttemptResult)
	if ok && result.err == err {
		c.Set(quotaCooldownAppliedContextKey, nil)
	}
}
