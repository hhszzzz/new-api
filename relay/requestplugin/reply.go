package requestplugin

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// StageReply is the stage name of reply checks in steps and records.
const StageReply = jsplugin.ReplyHook

// Parts of the reply check contract (pluginkit/v1.md).
const (
	// replyMask replaces every masked span; plugins cannot choose it.
	replyMask = "***"
	// replyCallUnits is the new text, in UTF-16 code units, an output of a
	// stream gathers between two calls of the reply hooks; the first call
	// comes with its first text.
	replyCallUnits = 32
	// replyTranscriptMasked is the stop code of an answer whose audio
	// transcript an instance masked: the audio already went out.
	replyTranscriptMasked = "masked"
)

// replyEndpoint reports the endpoints reply checks cover: Chat Completions,
// Responses, Claude Messages and Gemini generateContent and
// streamGenerateContent.
func replyEndpoint(format relaytypes.RelayFormat, mode int, path string) bool {
	switch format {
	case relaytypes.RelayFormatOpenAI:
		return mode == relayconstant.RelayModeChatCompletions
	case relaytypes.RelayFormatOpenAIResponses:
		return mode == relayconstant.RelayModeResponses
	case relaytypes.RelayFormatClaude:
		return true
	case relaytypes.RelayFormatGemini:
		return strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent")
	}
	return false
}

// Reply starts the reply checks of a channel attempt, and the report capture
// when the attempt brings a report instance: before the attempt's handler
// runs, after its channel is selected. The instances are those of
// the attempt that export reply and match the request's model. The returned
// function ends the checks once the handler returned; call it whether or not
// the attempt succeeded. Without a matching instance, or on an endpoint the
// checks do not cover, the response path stays as it is and the function
// does nothing.
func Reply(c *gin.Context, format relaytypes.RelayFormat, info *relaycommon.RelayInfo) func() {
	plan := planOf(c)
	if plan == nil || info == nil {
		return func() {}
	}
	setting, _ := common.GetContextKeyType[hostdto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	group := requestGroup(c)
	channelType := 0
	if info.ChannelMeta != nil {
		channelType = info.ChannelType
	}
	// The attempt's channel and settled group may bring report instances.
	// Their capture goes below this check, so a report gets what the client
	// got. A Realtime session reports each response itself.
	if format != relaytypes.RelayFormatOpenAIRealtime {
		plan.capture(c, group, info.OriginModelName, channelType, setting.RequestPlugins)
	}
	if !plan.replies || !replyEndpoint(format, info.RelayMode, c.Request.URL.Path) {
		return func() {}
	}
	instances := plan.scope(StageReply, group, info.OriginModelName, channelType, setting.RequestPlugins)
	// Skip buffering only for known pass-through replies. Capture above and
	// any other matching reply checks still run.
	instances = slices.DeleteFunc(instances, func(instance *request_plugin_setting.Instance) bool {
		return instance.BuiltinReplyOff && plugins.IsEmbedded(plan.plugins[instance.Plugin])
	})
	if len(instances) == 0 {
		return func() {}
	}
	parent := c.Request.Context()
	ctx, cancel := context.WithCancel(parent)
	writer := &replyWriter{
		ResponseWriter: c.Writer,
		c:              c,
		info:           info,
		format:         format,
		check:          newReplyCheck(ctx, plan, instances),
		parent:         parent,
		cancel:         cancel,
		recordAt:       -1,
	}
	// A stop cancels this context: the handler then ends the attempt as for a
	// client that went away, and the upstream request is canceled.
	c.Request = c.Request.WithContext(ctx)
	c.Writer = writer
	return writer.finish
}

// replyTarget is one instance of a reply check and what it did over the whole
// answer, which the steps and the record show once.
type replyTarget struct {
	instance *request_plugin_setting.Instance
	plugin   *jsplugin.LoadedPlugin
	// skipped is set when the instance let the rest of the answer pass, or
	// failed and its plugin is optional: the text passes it unchanged for the
	// rest of the answer.
	skipped   bool
	action    string
	masked    int
	findings  []relaycommon.RequestPluginFinding
	notice    jsplugin.LocalizedText
	duration  time.Duration
	errClass  string
	detail    string
	rejected  string
	unchecked bool
}

// replyOutput is one answer of a reply: the upstream text the instances have
// not read yet, what each instance holds back, and the released text not sent
// yet.
type replyOutput struct {
	index int
	// received and fed count the upstream text in UTF-16 code units: all of
	// it, and what the instances have read.
	received int
	fed      int
	pending  string
	// ended is set when no more upstream text follows, closed once the
	// instances read the end.
	ended  bool
	closed bool
	// held and offset are, per instance, the text it holds back and the code
	// units of its input it passed on.
	held   []string
	offset []int
	out    string
	// released is what the client got, for the full-text events.
	released strings.Builder
	// deltas is set when the client gets the text as deltas, so released
	// text with no event to carry it gets one.
	deltas bool
	// The Responses or Realtime output part, for the delta events the host
	// writes.
	itemID       string
	outputIndex  int
	contentIndex int
	// responseID and deltaName are the Realtime response and the type of
	// its delta events.
	responseID string
	deltaName  string
	// readonly marks the transcript of Realtime audio: its text is read, not
	// held or rewritten, and a mask on it stops the answer.
	readonly bool
	// marks are, in a whole answer whose output spans several text parts, the
	// byte offsets in its text where each later part starts. The masks move
	// them, so each part gets its own text back.
	marks []int
}

// replyStop is what ended an answer: a plugin's stop, or a failure of an
// instance whose plugin is not optional.
type replyStop struct {
	instance string
	code     string
	message  string
	failed   bool
	class    string
	detail   string
	// text is the text of each output as the earlier instances left it.
	text map[int]string
}

// replyCheck runs the reply hooks of one answer in pipeline order: each
// instance reads what the previous one released.
type replyCheck struct {
	ctx     context.Context
	call    Call
	stream  bool
	targets []*replyTarget
	outputs map[int]*replyOutput
	order   []int
	// parts numbers the Responses output parts by output and content index.
	parts map[[2]int]int
	stop  *replyStop
}

func newReplyCheck(ctx context.Context, plan *Plan, instances []*request_plugin_setting.Instance) *replyCheck {
	check := &replyCheck{ctx: ctx, outputs: map[int]*replyOutput{}, parts: map[[2]int]int{}}
	for _, instance := range instances {
		check.targets = append(check.targets, &replyTarget{instance: instance, plugin: plan.plugins[instance.Plugin]})
	}
	return check
}

func (r *replyCheck) output(index int) *replyOutput {
	output := r.outputs[index]
	if output == nil {
		output = &replyOutput{index: index, held: make([]string, len(r.targets)), offset: make([]int, len(r.targets))}
		r.outputs[index] = output
		r.order = append(r.order, index)
	}
	return output
}

// part is the output of a Responses output part.
func (r *replyCheck) part(outputIndex, contentIndex int) *replyOutput {
	key := [2]int{outputIndex, contentIndex}
	index, known := r.parts[key]
	if !known {
		index = len(r.parts)
		r.parts[key] = index
	}
	output := r.output(index)
	output.outputIndex, output.contentIndex = outputIndex, contentIndex
	return output
}

// add appends upstream text to an output.
func (r *replyCheck) add(output *replyOutput, text string) {
	output.pending += text
	output.received += jsplugin.UTF16Len(text)
	if output.closed && text != "" {
		output.closed = false
	}
}

// markUnchecked records every instance as unable to read the answer.
func (r *replyCheck) markUnchecked() {
	for _, target := range r.targets {
		target.unchecked = true
		if target.action == "" {
			target.action = "unchecked"
		}
	}
}

// run passes the unread text of batch through the instances in order and
// adds what the last one released to each output's out. An ended output's
// call is final. It returns false when an instance stopped the answer.
func (r *replyCheck) run(batch []*replyOutput) bool {
	inputs := make([]string, len(batch))
	for i, output := range batch {
		inputs[i], output.pending, output.fed = output.pending, "", output.received
	}
	for position, target := range r.targets {
		var outputs []jsplugin.ReplyOutput
		var members []int
		for i, output := range batch {
			text := output.held[position] + inputs[i]
			if target.skipped {
				inputs[i], output.held[position] = text, ""
				continue
			}
			if inputs[i] == "" && !output.ended {
				continue
			}
			outputs = append(outputs, jsplugin.ReplyOutput{Index: output.index, Text: text, Offset: output.offset[position], Final: output.ended})
			members = append(members, i)
		}
		if len(outputs) == 0 {
			continue
		}
		result, err := r.callTarget(target, outputs)
		if err == nil && result.Action == "pass" || err != nil && target.plugin.Meta.Optional {
			target.skipped = true
			for k, i := range members {
				inputs[i], batch[i].held[position] = outputs[k].Text, ""
			}
			continue
		}
		if err != nil || result.Action == "stop" {
			stop := &replyStop{instance: target.instance.ID, code: result.Code, message: result.Message, text: map[int]string{}}
			if err != nil {
				stop.code, stop.failed, stop.class, stop.detail = string(types.ErrorCodeRequestPluginFailed), true, target.errClass, target.detail
			}
			for k, output := range outputs {
				stop.text[output.Index] = outputs[k].Text
			}
			r.stop = stop
			return false
		}
		for k, i := range members {
			release := result
			if batch[i].readonly {
				release.Hold = 0
			}
			released, held, units, applied := releaseReply(outputs[k], release)
			if batch[i].readonly && len(applied) > 0 {
				// The audio of a transcript already went out, so a mask on it
				// stops the answer.
				for _, mask := range applied {
					if mask.Category != "" {
						target.addFinding(jsplugin.TransformFinding{Rule: mask.Category, Category: mask.Category, Count: 1})
					}
				}
				target.action, target.rejected = "stop", replyTranscriptMasked
				stop := &replyStop{instance: target.instance.ID, code: replyTranscriptMasked, text: map[int]string{}}
				for _, output := range outputs {
					stop.text[output.Index] = output.Text
				}
				r.stop = stop
				return false
			}
			if batch[i].marks != nil {
				// A whole answer holds nothing, so the call's text is the input.
				batch[i].marks = shiftMarks(batch[i].marks, outputs[k].Text, applied)
			}
			batch[i].held[position], inputs[i] = held, released
			batch[i].offset[position] += units
			target.masked += len(applied)
			for _, mask := range applied {
				if mask.Category != "" {
					target.addFinding(jsplugin.TransformFinding{Rule: mask.Category, Category: mask.Category, Count: 1})
				}
			}
		}
	}
	for i, output := range batch {
		output.out += inputs[i]
		output.closed = output.closed || output.ended
	}
	return true
}

// passed reports an answer every instance let pass: no hook is called for
// the rest of it.
func (r *replyCheck) passed() bool {
	for _, target := range r.targets {
		if !target.skipped {
			return false
		}
	}
	return true
}

// masked reports an answer whose text an instance masked.
func (r *replyCheck) masked() bool {
	return slices.ContainsFunc(r.targets, func(target *replyTarget) bool { return target.masked > 0 })
}

// releaseAll releases the text every output has not passed on yet, once
// every instance let the answer pass.
func (r *replyCheck) releaseAll() {
	var batch []*replyOutput
	for _, index := range r.order {
		output := r.outputs[index]
		if output.pending != "" || slices.ContainsFunc(output.held, func(held string) bool { return held != "" }) {
			batch = append(batch, output)
		}
	}
	r.run(batch)
}

// callTarget calls one instance's reply hook and keeps what it did for the
// steps and the record.
func (r *replyCheck) callTarget(target *replyTarget, outputs []jsplugin.ReplyOutput) (jsplugin.ReplyResult, error) {
	call := r.call
	tctx := jsplugin.TransformContext{
		Stage:         StageReply,
		Format:        call.Format,
		Path:          call.Path,
		Model:         call.Model,
		UpstreamModel: call.UpstreamModel,
		Group:         call.Group,
		Channel:       call.Channel,
		Attempt:       call.Attempt,
		User:          call.User,
		Token:         call.Token,
		Instance:      jsplugin.TransformInstance{ID: target.instance.ID, Name: target.instance.Name},
		Config:        target.instance.Config,
	}
	ctx := jsplugin.WithFetcher(r.ctx, service.RequestPluginFetcher(target.plugin, target.instance.Config))
	started := time.Now()
	result, err := target.plugin.CallReply(ctx, tctx, r.stream, outputs)
	target.duration += time.Since(started)
	if err != nil {
		target.action, target.errClass = "fail", jsplugin.TransformErrorFailed
		var transformErr *jsplugin.TransformError
		if errors.As(err, &transformErr) {
			target.errClass = transformErr.Class
		}
		target.detail = target.errClass + ": " + err.Error()
		if transformErr != nil && transformErr.Thrown != "" {
			target.detail += ": " + transformErr.Thrown
		}
		if !target.plugin.Meta.Optional {
			target.rejected = string(types.ErrorCodeRequestPluginFailed)
		}
		return result, err
	}
	for _, finding := range result.Findings {
		target.addFinding(finding)
	}
	if len(result.Notice) > 0 {
		target.notice = maps.Clone(result.Notice)
	}
	if result.Action == "stop" {
		target.action, target.rejected = "stop", result.Code
	} else if target.action == "" || target.action == "unchecked" {
		target.action = "continue"
	}
	return result, nil
}

// addFinding counts a finding by rule and category, at most 64 of them.
func (t *replyTarget) addFinding(finding jsplugin.TransformFinding) {
	for i := range t.findings {
		if t.findings[i].Rule == finding.Rule && t.findings[i].Category == finding.Category {
			t.findings[i].Count += finding.Count
			return
		}
	}
	if len(t.findings) < 64 {
		t.findings = append(t.findings, relaycommon.RequestPluginFinding{Rule: finding.Rule, Category: finding.Category, Count: finding.Count})
	}
}

// steps are the audit steps of the instances that ran or could not read the
// answer, once each.
func (r *replyCheck) steps() []Step {
	var steps []Step
	for _, target := range r.targets {
		if target.action == "" {
			continue
		}
		steps = append(steps, Step{RequestPluginStep: relaycommon.RequestPluginStep{
			Instance:   target.instance.ID,
			Name:       target.instance.Name,
			Plugin:     target.instance.Plugin,
			Version:    target.plugin.Meta.Version,
			Stage:      StageReply,
			Action:     target.action,
			Effects:    target.masked,
			Findings:   slices.Clone(target.findings),
			DurationMS: target.duration.Milliseconds(),
			Error:      target.errClass,
		}, Detail: target.detail})
	}
	return steps
}

// record is the public record of the instances that masked, found or stopped
// something, or could not read the answer.
func (r *replyCheck) record() []relaycommon.RequestPluginRecord {
	var record []relaycommon.RequestPluginRecord
	for _, target := range r.targets {
		entry := relaycommon.RequestPluginRecord{Plugin: target.instance.Plugin, Name: pluginName(target.plugin.Meta), Stage: StageReply, Masked: target.masked, Unchecked: target.unchecked}
		for _, finding := range target.findings {
			index := slices.IndexFunc(entry.Findings, func(count relaycommon.RequestPluginCount) bool { return count.Category == finding.Category })
			if index < 0 {
				entry.Findings = append(entry.Findings, relaycommon.RequestPluginCount{Category: finding.Category, Count: finding.Count})
			} else {
				entry.Findings[index].Count += finding.Count
			}
		}
		if len(target.notice) > 0 {
			entry.Notice = maps.Clone(target.notice)
		}
		if target.rejected != "" {
			entry.Rejected = &relaycommon.RequestPluginRejected{Code: target.rejected}
		}
		if recorded(entry) {
			record = append(record, entry)
		}
	}
	return record
}

// releaseReply applies one instance's result to one output of its call: the
// masks, merged where they overlap, become replyMask, and the last hold code
// units stay back unless the output is final. A mask across that point is
// released whole. It returns the released text, the held text, the code
// units of the input released, and the masks it applied.
func releaseReply(output jsplugin.ReplyOutput, result jsplugin.ReplyResult) (string, string, int, []jsplugin.ReplyMask) {
	var masks []jsplugin.ReplyMask
	for _, mask := range result.Masks {
		if mask.Index == output.Index {
			masks = append(masks, mask)
		}
	}
	slices.SortFunc(masks, func(a, b jsplugin.ReplyMask) int { return cmp.Compare(a.Start, b.Start) })
	var merged []jsplugin.ReplyMask
	for _, mask := range masks {
		if last := len(merged) - 1; last >= 0 && mask.Start < merged[last].End {
			merged[last].End = max(merged[last].End, mask.End)
			continue
		}
		merged = append(merged, mask)
	}
	text := output.Text
	cut := jsplugin.UTF16Len(text)
	if !output.Final {
		cut = max(0, cut-result.Hold)
	}
	for _, mask := range merged {
		if mask.Start < cut && cut < mask.End {
			cut = mask.End
		}
	}
	end := utf16Byte(text, cut, false)
	var released strings.Builder
	var applied []jsplugin.ReplyMask
	from := 0
	for _, mask := range merged {
		start, stop := utf16Byte(text, mask.Start, false), utf16Byte(text, mask.End, true)
		if stop > end {
			break
		}
		released.WriteString(text[from:start])
		released.WriteString(replyMask)
		from = stop
		applied = append(applied, mask)
	}
	released.WriteString(text[from:end])
	return released.String(), text[end:], jsplugin.UTF16Len(text[:end]), applied
}

// shiftMarks moves the part marks of text past the masks applied to it,
// which releaseReply merged and sorted. A mask across a mark stays with the
// part where it starts: the mark moves to the end of its replyMask.
func shiftMarks(marks []int, text string, masks []jsplugin.ReplyMask) []int {
	shifted := slices.Clone(marks)
	// From the last mask back, so each mask's offsets still hold in text.
	for m := len(masks) - 1; m >= 0; m-- {
		start, stop := utf16Byte(text, masks[m].Start, false), utf16Byte(text, masks[m].End, true)
		for i, mark := range marks {
			switch {
			case mark >= stop:
				shifted[i] += len(replyMask) - (stop - start)
			case mark > start:
				shifted[i] = start + len(replyMask)
			}
		}
	}
	return shifted
}

// utf16Byte is the byte offset in text of a UTF-16 offset. Inside a
// surrogate pair it rounds down, or up when up is set.
func utf16Byte(text string, units int, up bool) int {
	count := 0
	for index := 0; index < len(text); {
		if count >= units {
			return index
		}
		r, size := utf8.DecodeRuneInString(text[index:])
		width := 1
		if r >= 0x10000 {
			width = 2
		}
		if count+width > units {
			if up {
				return index + size
			}
			return index
		}
		count += width
		index += size
	}
	return len(text)
}

// replyField is a text member of an answer or a stream event: Path in sjson
// syntax, Text its value, and Present whether the member exists (a finish
// chunk may carry text it did not have).
