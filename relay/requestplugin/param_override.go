package requestplugin

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/tidwall/gjson"
)

var rejectCodePattern = regexp.MustCompile(`^[a-z0-9_.-]{1,64}$`)

func init() {
	jsplugin.SetParamOverrideFunc(ParamOverride)
}

// ParamOverride is utils.paramOverride(body, override): the channel param
// override DSL run on a stage hook's body, with a condition context built
// from the hook's ctx. A DSL return_error comes back as {reject: {code,
// message}}; the headers it returns are those the override set or removed.
// The DSL reads no header values: the channel's header override, which may
// hold credentials, is not in its context. The channel applies it after the
// plugin's header changes anyway.
func ParamOverride(tctx jsplugin.TransformContext, body json.RawMessage, override json.RawMessage) (json.RawMessage, error) {
	var rules map[string]any
	if err := common.Unmarshal(override, &rules); err != nil || rules == nil {
		return nil, fmt.Errorf("utils.paramOverride override must be a JSON object")
	}
	upstreamModel := tctx.UpstreamModel
	if upstreamModel == "" {
		upstreamModel = tctx.Model
	}
	context := map[string]any{
		"model":          upstreamModel,
		"upstream_model": upstreamModel,
		"original_model": tctx.Model,
		"using_group":    tctx.Group,
		"request_path":   tctx.Path,
		"format":         tctx.Format,
		"retry_index":    tctx.Attempt,
		"is_retry":       tctx.Attempt > 0,
		"retry":          map[string]any{"index": tctx.Attempt, "is_retry": tctx.Attempt > 0},
	}
	if tctx.Channel != nil {
		context["channel_id"], context["channel_type"] = tctx.Channel.ID, tctx.Channel.Type
	}
	result, set, removed, err := relaycommon.ApplyPluginParamOverride(body, rules, context, nil)
	if err != nil {
		returned, ok := relaycommon.AsParamOverrideReturnError(err)
		if !ok {
			return nil, err
		}
		code := strings.ToLower(strings.TrimSpace(returned.Code))
		if !rejectCodePattern.MatchString(code) {
			code = "param_override"
		}
		message := strings.TrimSpace(returned.Message)
		if utf8.RuneCountInString(message) > 256 {
			message = string([]rune(message)[:256])
		}
		return common.Marshal(map[string]any{"reject": map[string]string{"code": code, "message": message}})
	}
	reply := map[string]any{"body": json.RawMessage(result)}
	if len(set) > 0 || len(removed) > 0 {
		headers := map[string]any{}
		if len(set) > 0 {
			headers["set"] = set
		}
		if len(removed) > 0 {
			headers["remove"] = removed
		}
		reply["headers"] = headers
	}
	return common.Marshal(reply)
}

type paramOverrideApplication struct {
	body    json.RawMessage
	headers *requestpatch.Effect
	reject  *jsplugin.TransformResult
}

// runParamOverrideEffect applies a param.override effect: it runs the
// parameter override language on the outbound body and returns the new body,
// a validated header patch for the headers it set or removed, or the
// rejection a return_error operation asked for.
func runParamOverrideEffect(tctx jsplugin.TransformContext, body []byte, override json.RawMessage) (paramOverrideApplication, error) {
	if tctx.Stage != StageOutbound {
		return paramOverrideApplication{}, fmt.Errorf("param.override is available in outbound only")
	}
	raw, err := ParamOverride(tctx, body, override)
	if err != nil {
		return paramOverrideApplication{}, err
	}
	var reply struct {
		Body    json.RawMessage `json:"body"`
		Headers *struct {
			Set    map[string]string `json:"set"`
			Remove []string          `json:"remove"`
		} `json:"headers"`
		Reject *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"reject"`
	}
	if err = common.Unmarshal(raw, &reply); err != nil {
		return paramOverrideApplication{}, fmt.Errorf("parameter override produced an invalid result")
	}
	if reply.Reject != nil {
		return paramOverrideApplication{reject: &jsplugin.TransformResult{
			Action:  "reject",
			Code:    reply.Reject.Code,
			Message: reply.Reject.Message,
		}}, nil
	}
	if len(reply.Body) == 0 || !gjson.ValidBytes(reply.Body) {
		return paramOverrideApplication{}, fmt.Errorf("parameter override produced no JSON body")
	}
	if int64(len(reply.Body)) > requestpatch.MaxBodyBytes() {
		return paramOverrideApplication{}, fmt.Errorf("the overridden body would exceed %d MB: %w", requestpatch.MaxBodyBytes()>>20, common.ErrRequestBodyTooLarge)
	}
	application := paramOverrideApplication{body: reply.Body}
	if introducesMediaReference(body, reply.Body) {
		return paramOverrideApplication{reject: &jsplugin.TransformResult{
			Action:  "reject",
			Code:    "param_override_media_reference",
			Message: "The parameter override cannot add or replace a media reference",
		}}, nil
	}
	if reply.Headers == nil {
		return application, nil
	}
	if len(reply.Headers.Set)+len(reply.Headers.Remove) > requestpatch.MaxHeaders {
		return paramOverrideApplication{reject: &jsplugin.TransformResult{
			Action:  "reject",
			Code:    "param_override_too_many_headers",
			Message: "The parameter override changes too many headers",
		}}, nil
	}
	if len(reply.Headers.Set) == 0 && len(reply.Headers.Remove) == 0 {
		return application, nil
	}
	effect := requestpatch.Effect{
		Type:   requestpatch.EffectHeaderPatch,
		Set:    reply.Headers.Set,
		Remove: reply.Headers.Remove,
	}
	if _, _, err = requestpatch.Apply(nil, nil, []requestpatch.Effect{effect}, relaycommon.IsRequestPluginProtectedHeader); err != nil {
		return paramOverrideApplication{}, err
	}
	application.headers = &effect
	return application, nil
}

var jsonPointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func walkMediaPlaceholderStrings(data []byte, visit func(path, text string)) {
	var walk func(value gjson.Result, path string)
	walk = func(value gjson.Result, path string) {
		switch {
		case value.IsObject():
			value.ForEach(func(key, child gjson.Result) bool {
				walk(child, path+"/"+jsonPointerEscaper.Replace(key.String()))
				return true
			})
		case value.IsArray():
			value.ForEach(func(key, child gjson.Result) bool {
				walk(child, path+"/"+key.String())
				return true
			})
		case value.Type == gjson.String && mediaPlaceholder.MatchString(value.Str):
			visit(path, value.Str)
		}
	}
	walk(gjson.ParseBytes(data), "")
}

// introducesMediaReference reports whether an override added a media
// placeholder or changed a string that contains one. Unchanged placeholders
// stay valid even when array changes move their path, and deleting one is
// harmless.
func introducesMediaReference(before, after []byte) bool {
	existing := map[string]int{}
	walkMediaPlaceholderStrings(before, func(_, text string) {
		existing[text]++
	})
	introduced := false
	walkMediaPlaceholderStrings(after, func(_, text string) {
		if existing[text] > 0 {
			existing[text]--
			return
		}
		introduced = true
	})
	return introduced
}
