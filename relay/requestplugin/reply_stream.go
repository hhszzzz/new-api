package requestplugin

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaydto "github.com/QuantumNous/new-api/relaykit/dto"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	replyUndecided = iota
	// replyPassing passes everything on as it is: an error response, an
	// answer the host cannot read, or a finished check.
	replyPassing
	replyStream
	replyWhole
)

// replyWriter runs the reply checks on what the handler writes and passes on
// what they release. It sits between the handler and the report capture, so
// report sees what the client got.
type replyWriter struct {
	gin.ResponseWriter
	c      *gin.Context
	info   *relaycommon.RelayInfo
	format relaytypes.RelayFormat
	check  *replyCheck
	parent context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	mode   int
	// status is the status the handler set and the writer has not passed on.
	status int
	// buffer is the answer so far, or the unfinished event of a stream.
	buffer  []byte
	queue   []*replyEvent
	stopped bool
	// responsesSequence is the last sequence number written to a Responses
	// stream. Reply checks can synthesize delta events when a full-text event
	// is the first text for an output, so sequence numbers are assigned when
	// events leave the queue rather than when the handler writes them.
	responsesSequence     int
	responsesSequenceSeen bool
	// socket is set on a WebSocket, where each event is one message: it
	// sends one to the client. info is then nil when the session keeps the
	// steps and the record itself.
	socket func([]byte)
	// recordAt and stepAt are where the attempt's entries end on info.
	recordAt int
	stepAt   int
	// chunk is the last Chat Completions chunk, for the chunks the host
	// writes.
	chunk gjson.Result
}

// replyEvent is a stream event waiting for its text.
type replyEvent struct {
	raw    []byte
	lines  []string
	data   []byte
	fields []replyField
	full   []replyField
	// after holds, for an event without text, the received count of each
	// output when it arrived; it waits until the instances released that
	// text.
	after map[*replyOutput]int
}

func (w *replyWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// gin renders with -1 to keep the status as it is.
	if code <= 0 {
		return
	}
	if w.mode == replyUndecided || w.mode == replyWhole {
		w.status = code
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *replyWriter) WriteHeaderNow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.mode == replyUndecided {
		w.decide()
	}
	if w.mode != replyWhole {
		w.ResponseWriter.WriteHeaderNow()
	}
}

func (w *replyWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return len(data), nil
	}
	if w.mode == replyUndecided {
		w.decide()
	}
	switch w.mode {
	case replyStream:
		w.buffer = append(w.buffer, data...)
		w.events()
		return len(data), nil
	case replyWhole:
		w.buffer = append(w.buffer, data...)
		if w.wholeComplete() {
			w.finishWhole()
		}
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}

func (w *replyWriter) WriteString(text string) (int, error) {
	return w.Write([]byte(text))
}

func (w *replyWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.mode == replyUndecided || w.mode == replyWhole || w.stopped {
		return
	}
	w.ResponseWriter.Flush()
}

func (w *replyWriter) Status() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *replyWriter) Written() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseWriter.Written() || len(w.buffer) > 0 || len(w.queue) > 0
}

// Unwrap lets http.ResponseController reach the connection.
func (w *replyWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// decide reads the first response the handler writes: a 2xx event stream
// or JSON body is an answer to check, an error passes on as it is, and any
// other answer, or a compressed one, is recorded as unchecked.
func (w *replyWriter) decide() {
	w.check.call = attemptCall(w.c, w.info)
	w.check.call.Format = string(w.format)
	header := w.ResponseWriter.Header()
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(header.Get("Content-Type"), ";")[0]))
	status := cmp.Or(w.status, http.StatusOK)
	encoding := strings.ToLower(header.Get("Content-Encoding"))
	switch {
	case status < 200 || status > 299:
		w.mode = replyPassing
	case encoding != "" && encoding != "identity":
		w.mode = replyPassing
		w.check.markUnchecked()
		w.sync()
	case mediaType == "text/event-stream":
		w.mode = replyStream
		w.check.stream = true
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		w.mode = replyWhole
		return
	default:
		w.mode = replyPassing
		w.check.markUnchecked()
		w.sync()
	}
	if w.status != 0 {
		w.ResponseWriter.WriteHeader(w.status)
		w.status = 0
	}
}

// wholeComplete reports a non-stream answer whose bytes all arrived: its
// Content-Length, or else a whole JSON value.
func (w *replyWriter) wholeComplete() bool {
	if length, err := strconv.Atoi(w.ResponseWriter.Header().Get("Content-Length")); err == nil && length >= 0 {
		return len(w.buffer) >= length
	}
	return gjson.ValidBytes(w.buffer)
}

// finishWhole checks a non-stream answer and writes what the client gets.
func (w *replyWriter) finishWhole() {
	body := w.buffer
	w.buffer, w.mode = nil, replyPassing
	status := cmp.Or(w.status, http.StatusOK)
	w.status = 0
	answer := w.check.whole(w.format, body)
	w.sync()
	if w.check.stop != nil {
		w.stopped = true
		apiErr := w.stopError()
		encoded, _ := common.Marshal(replyErrorBody(w.c, w.format, apiErr))
		header := w.ResponseWriter.Header()
		header.Set("Content-Type", "application/json; charset=utf-8")
		header.Set("Content-Length", strconv.Itoa(len(encoded)))
		w.ResponseWriter.WriteHeader(apiErr.StatusCode)
		_, _ = w.ResponseWriter.Write(encoded)
		return
	}
	if w.ResponseWriter.Header().Get("Content-Length") != "" {
		w.ResponseWriter.Header().Set("Content-Length", strconv.Itoa(len(answer)))
	}
	w.ResponseWriter.WriteHeader(status)
	_, _ = w.ResponseWriter.Write(answer)
}

// stopError is the error the client gets for the stop, and logs a failure.
func (w *replyWriter) stopError() *types.NewAPIError {
	stop := w.check.stop
	var apiErr *types.NewAPIError
	if stop.failed {
		logger.LogWarn(w.c, common.LogText("request plugin instance %s (%s) failed at %s: %s", stop.instance, w.targetPlugin(stop.instance), StageReply, stop.class))
		apiErr = types.NewErrorWithStatusCode(errors.New(i18n.T(w.c, i18n.MsgRelayRequestPluginFailed)), types.ErrorCodeRequestPluginFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	} else {
		message := stop.message
		if message == "" {
			message = i18n.T(w.c, i18n.MsgRelayResponseRejected)
		}
		apiErr = types.NewErrorWithStatusCode(fmt.Errorf("%s (code: %s)", message, stop.code), types.ErrorCodeResponseRejected, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), w.c.GetString(common.RequestIdKey)))
	return apiErr
}

func (w *replyWriter) targetPlugin(instance string) string {
	for _, target := range w.check.targets {
		if target.instance.ID == instance {
			return target.instance.Plugin
		}
	}
	return ""
}

// replyErrorBody is an error as the client's format writes it.
func replyErrorBody(c *gin.Context, format relaytypes.RelayFormat, apiErr *types.NewAPIError) gin.H {
	upstreamURLs := common.UpstreamAddresses(c)
	if format == relaytypes.RelayFormatClaude {
		return gin.H{"type": "error", "error": apiErr.ToClaudeError(upstreamURLs...)}
	}
	return gin.H{"error": apiErr.ToOpenAIError(upstreamURLs...)}
}

// events reads the whole events of the buffer.
func (w *replyWriter) events() {
	for !w.stopped {
		end, size := bytes.Index(w.buffer, []byte("\n\n")), 2
		if crlf := bytes.Index(w.buffer, []byte("\r\n\r\n")); crlf >= 0 && (end < 0 || crlf < end) {
			end, size = crlf, 4
		}
		if end < 0 {
			return
		}
		block := bytes.Clone(w.buffer[:end+size])
		w.buffer = w.buffer[end+size:]
		w.event(block)
	}
}

// event takes one stream event: its text goes to the instances, and the event
// waits in order until they released it.
func (w *replyWriter) event(block []byte) {
	event := &replyEvent{raw: block}
	var data []string
	for line := range strings.SplitSeq(strings.TrimRight(string(block), "\r\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		if field == "data" {
			data = append(data, strings.TrimPrefix(value, " "))
			if len(data) == 1 {
				event.lines = append(event.lines, "")
			}
			continue
		}
		event.lines = append(event.lines, line)
	}
	// A comment or a ping carries nothing to keep in order. An empty line in
	// lines stands for the data lines.
	if data == nil && !slices.ContainsFunc(event.lines, func(line string) bool { return !strings.HasPrefix(line, ":") }) {
		w.out(block)
		return
	}
	payload := strings.Join(data, "\n")
	endAll := payload == "[DONE]"
	var ends []*replyOutput
	if !endAll && gjson.Valid(payload) {
		parsed := gjson.Parse(payload)
		if w.format == relaytypes.RelayFormatClaude && parsed.Get("type").Str == "ping" {
			w.out(block)
			return
		}
		event.data = []byte(payload)
		event.fields, event.full, ends, endAll = w.eventFields(parsed)
	} else if payload != "" && !endAll {
		w.check.markUnchecked()
	}
	w.take(event, ends, endAll)
}

// message takes one event of a WebSocket stream: a whole JSON message the
// session already decoded.
func (w *replyWriter) message(payload []byte) {
	event := &replyEvent{raw: payload, lines: []string{""}, data: payload}
	var ends []*replyOutput
	var endAll bool
	event.fields, event.full, ends, endAll = w.eventFields(gjson.ParseBytes(payload))
	w.take(event, ends, endAll)
}

// take passes the text of one stream event to the instances, and queues the
// event until they released it. A transcript is read only: its event goes
// out in order and waits for nothing.
func (w *replyWriter) take(event *replyEvent, ends []*replyOutput, endAll bool) {
	fields := event.fields[:0]
	for _, field := range event.fields {
		w.check.add(field.output, field.text)
		field.upTo = field.output.received
		if !field.output.readonly {
			fields = append(fields, field)
		}
	}
	event.fields = fields
	for _, field := range event.full {
		// An output the client only gets whole is read from this event.
		if field.output.received == 0 && !field.output.closed {
			w.check.add(field.output, field.text)
		}
		field.output.ended = true
	}
	for _, output := range ends {
		output.ended = true
	}
	passed := w.check.passed()
	var batch []*replyOutput
	for _, index := range w.check.order {
		output := w.check.outputs[index]
		if endAll {
			output.ended = true
		}
		switch {
		case output.ended && (!output.closed || output.pending != ""),
			output.pending != "" && (passed || output.fed == 0 || output.received-output.fed >= replyCallUnits),
			len(event.fields) == 0 && output.pending != "" && !output.readonly:
			batch = append(batch, output)
		}
	}
	if len(batch) > 0 && !w.check.run(batch) {
		w.stopStream()
		return
	}
	if !passed && w.check.passed() {
		w.check.releaseAll()
	}
	if len(event.fields) == 0 {
		event.after = map[*replyOutput]int{}
		for _, output := range w.check.outputs {
			if !output.readonly {
				event.after[output] = output.received
			}
		}
	}
	w.queue = append(w.queue, event)
	w.drain(false)
	if w.check.passed() && !w.check.masked() {
		w.passThrough()
	}
	w.sync()
}

// passThrough hands the rest of a stream to the client as the handler writes
// it, once every instance let the answer pass with nothing masked: the
// events waiting go out, then the unfinished one.
func (w *replyWriter) passThrough() {
	w.drain(true)
	w.releaseOut()
	if len(w.buffer) > 0 {
		w.out(w.buffer)
		w.buffer = nil
	}
	w.mode = replyPassing
}

// out writes to the client: one message on a WebSocket, stream bytes
// otherwise.
func (w *replyWriter) out(data []byte) {
	if w.socket != nil {
		w.socket(data)
		return
	}
	_, _ = w.ResponseWriter.Write(data)
}

// eventFields reads the text of a stream event in the client's format: delta
// fields, full-text fields, the outputs it ends, and whether it ends them
// all.
func (w *replyWriter) eventFields(data gjson.Result) (fields, full []replyField, ends []*replyOutput, endAll bool) {
	r := w.check
	switch w.format {
	case relaytypes.RelayFormatOpenAI:
		if data.Get("choices").Exists() {
			w.chunk = data
		}
		for j, choice := range data.Get("choices").Array() {
			output := r.output(choiceIndex(choice, j))
			path := fmt.Sprintf("choices.%d.delta.content", j)
			content := choice.Get("delta.content")
			finished := choice.Get("finish_reason").String() != ""
			switch {
			case content.Type == gjson.String:
				output.deltas = true
				fields = append(fields, replyField{output: output, path: path, text: content.Str, present: true})
			case finished && choice.Get("delta").IsObject():
				// The finish chunk carries the text released at the end.
				fields = append(fields, replyField{output: output, path: path})
			}
			if finished {
				ends = append(ends, output)
			}
		}
	case relaytypes.RelayFormatOpenAIResponses:
		switch data.Get("type").Str {
		case "response.output_text.delta":
			output := r.part(int(data.Get("output_index").Int()), int(data.Get("content_index").Int()))
			output.deltas, output.itemID = true, data.Get("item_id").Str
			fields = append(fields, replyField{output: output, path: "delta", text: data.Get("delta").Str, present: true})
		case "response.content_part.added":
			if part := data.Get("part"); part.Get("type").Str == "output_text" && part.Get("text").Str != "" {
				output := r.part(int(data.Get("output_index").Int()), int(data.Get("content_index").Int()))
				output.deltas, output.itemID = true, data.Get("item_id").Str
				fields = append(fields, replyField{output: output, path: "part.text", text: part.Get("text").Str, present: true})
			}
		case "response.output_text.done":
			output := r.part(int(data.Get("output_index").Int()), int(data.Get("content_index").Int()))
			full = append(full, replyField{output: output, path: "text", text: data.Get("text").Str, present: true})
		case "response.content_part.done":
			if part := data.Get("part"); part.Get("type").Str == "output_text" {
				output := r.part(int(data.Get("output_index").Int()), int(data.Get("content_index").Int()))
				full = append(full, replyField{output: output, path: "part.text", text: part.Get("text").Str, present: true})
			}
		case "response.output_item.done":
			full = append(full, responsesItemFields(r, data.Get("item"), int(data.Get("output_index").Int()), "item")...)
		case "response.completed", "response.incomplete", "response.failed", "response.done":
			for i, item := range data.Get("response.output").Array() {
				full = append(full, responsesItemFields(r, item, i, fmt.Sprintf("response.output.%d", i))...)
			}
			endAll = true
		}
	case relaytypes.RelayFormatOpenAIRealtime:
		fields, full, endAll = r.realtimeFields(data)
	case relaytypes.RelayFormatClaude:
		index := int(data.Get("index").Int())
		switch data.Get("type").Str {
		case "content_block_start":
			if block := data.Get("content_block"); block.Get("type").Str == "text" {
				output := r.output(index)
				output.deltas = true
				if text := block.Get("text"); text.Str != "" {
					fields = append(fields, replyField{output: output, path: "content_block.text", text: text.Str, present: true})
				}
			}
		case "content_block_delta":
			if delta := data.Get("delta"); delta.Get("type").Str == "text_delta" {
				output := r.output(index)
				output.deltas = true
				fields = append(fields, replyField{output: output, path: "delta.text", text: delta.Get("text").Str, present: true})
			}
		case "content_block_stop":
			if output := r.outputs[index]; output != nil {
				ends = append(ends, output)
			}
		case "message_delta", "message_stop":
			endAll = true
		}
	case relaytypes.RelayFormatGemini:
		for j, candidate := range data.Get("candidates").Array() {
			candidateFields := geminiFields(r, candidate, j)
			for _, field := range candidateFields {
				field.output.deltas = true
			}
			fields = append(fields, candidateFields...)
			if candidate.Get("finishReason").String() != "" {
				ends = append(ends, r.output(choiceIndex(candidate, j)))
			}
		}
	}
	return fields, full, ends, endAll
}

// responsesItemFields are the output_text parts of a Responses message item
// at prefix.
func responsesItemFields(r *replyCheck, item gjson.Result, outputIndex int, prefix string) []replyField {
	if item.Get("type").Str != "message" {
		return nil
	}
	var fields []replyField
	for k, part := range item.Get("content").Array() {
		if text := part.Get("text"); part.Get("type").Str == "output_text" && text.Type == gjson.String {
			fields = append(fields, replyField{output: r.part(outputIndex, k), path: fmt.Sprintf("%s.content.%d.text", prefix, k), text: text.Str, present: true})
		}
	}
	return fields
}

// realtimeFields reads the text of a Realtime server event: the text of an
// answer, and the transcript of its audio, which is read only.
func (r *replyCheck) realtimeFields(data gjson.Result) (fields, full []replyField, endAll bool) {
	part := func(readonly bool) *replyOutput {
		output := r.part(int(data.Get("output_index").Int()), int(data.Get("content_index").Int()))
		output.itemID, output.responseID, output.readonly = data.Get("item_id").Str, data.Get("response_id").Str, readonly
		return output
	}
	switch name := data.Get("type").Str; name {
	case "response.text.delta", "response.output_text.delta":
		output := part(false)
		output.deltas, output.deltaName = true, name
		fields = append(fields, replyField{output: output, path: "delta", text: data.Get("delta").Str, present: true})
	case "response.audio_transcript.delta", "response.output_audio_transcript.delta":
		fields = append(fields, replyField{output: part(true), path: "delta", text: data.Get("delta").Str, present: true})
	case "response.text.done", "response.output_text.done":
		full = append(full, replyField{output: part(false), path: "text", text: data.Get("text").Str, present: true})
	case "response.audio_transcript.done", "response.output_audio_transcript.done":
		full = append(full, replyField{output: part(true), path: "transcript", text: data.Get("transcript").Str, present: true})
	case "response.content_part.added", "response.content_part.done":
		key, readonly, ok := realtimeText(data.Get("part"))
		if !ok {
			break
		}
		text := data.Get("part." + key).Str
		if name == "response.content_part.done" {
			full = append(full, replyField{output: part(readonly), path: "part." + key, text: text, present: true})
		} else if text != "" {
			output := part(readonly)
			output.deltas = output.deltas || !readonly
			fields = append(fields, replyField{output: output, path: "part." + key, text: text, present: true})
		}
	case "response.output_item.done":
		full = realtimeItemFields(r, data.Get("item"), int(data.Get("output_index").Int()), "item", false)
	case "conversation.item.created", "conversation.item.added", "conversation.item.done":
		// An item the answer already wrote to, as the conversation now holds
		// it.
		full = realtimeItemFields(r, data.Get("item"), -1, "item", true)
	case "response.done":
		for i, item := range data.Get("response.output").Array() {
			full = append(full, realtimeItemFields(r, item, i, fmt.Sprintf("response.output.%d", i), false)...)
		}
		endAll = true
	}
	return fields, full, endAll
}

// realtimeText is the text member of a Realtime content part: its text, or
// the transcript of its audio, which is read only.
func realtimeText(part gjson.Result) (key string, readonly, ok bool) {
	switch part.Get("type").Str {
	case "text", "output_text":
		return "text", false, part.Get("text").Type == gjson.String
	case "audio", "output_audio":
		return "transcript", true, part.Get("transcript").Type == gjson.String
	}
	return "", false, false
}

// realtimeItemFields are the text parts of a Realtime message item at
// prefix. known reads only parts whose output the answer already has, found
// by item id.
func realtimeItemFields(r *replyCheck, item gjson.Result, outputIndex int, prefix string, known bool) []replyField {
	if item.Get("type").Str != "message" {
		return nil
	}
	id := item.Get("id").Str
	var fields []replyField
	for k, content := range item.Get("content").Array() {
		key, readonly, ok := realtimeText(content)
		if !ok {
			continue
		}
		var output *replyOutput
		if known {
			for _, index := range r.order {
				if candidate := r.outputs[index]; candidate.itemID == id && id != "" && candidate.contentIndex == k {
					output = candidate
					break
				}
			}
			if output == nil {
				continue
			}
		} else {
			output = r.part(outputIndex, k)
			output.itemID, output.readonly = cmp.Or(output.itemID, id), readonly
		}
		fields = append(fields, replyField{output: output, path: fmt.Sprintf("%s.content.%d.%s", prefix, k, key), text: content.Get(key).Str, present: true})
	}
	return fields
}

// ready reports an event whose text the instances read, or, for an event
// without text, whose earlier text they all released.
func (w *replyWriter) ready(event *replyEvent) bool {
	for _, field := range event.fields {
		if field.output.fed < field.upTo {
			return false
		}
	}
	for output, received := range event.after {
		if received == 0 {
			continue
		}
		if output.fed < received || slices.ContainsFunc(output.held, func(held string) bool { return held != "" }) {
			return false
		}
	}
	return true
}

// drain writes the ready events in order; all writes every event.
func (w *replyWriter) drain(all bool) {
	for len(w.queue) > 0 && !w.stopped {
		event := w.queue[0]
		if !all && !w.ready(event) {
			return
		}
		w.queue = w.queue[1:]
		w.emit(event)
	}
}

// emit writes one event with the released text in its text fields. Before an
// event without text, released text that no event carried goes out in a
// delta event of its own.
func (w *replyWriter) emit(event *replyEvent) {
	if len(event.fields) == 0 {
		w.releaseOut()
	}
	data := event.data
	if len(event.fields) > 0 {
		data = fillFields(slices.Clone(data), event.fields)
	}
	for _, field := range event.full {
		if released := field.output.released.String(); released != field.text {
			if next, err := sjson.SetBytes(data, field.path, released); err == nil {
				data = next
			}
		}
	}
	if w.format == relaytypes.RelayFormatOpenAIResponses && gjson.ValidBytes(data) {
		data = w.sequenceResponsesEvent(data)
	}
	if bytes.Equal(data, event.data) {
		w.out(event.raw)
		return
	}
	if w.socket != nil {
		w.out(data)
		return
	}
	var block strings.Builder
	for _, line := range event.lines {
		if line == "" {
			block.WriteString("data: ")
			block.Write(data)
		} else {
			block.WriteString(line)
		}
		block.WriteByte('\n')
	}
	block.WriteByte('\n')
	w.out([]byte(block.String()))
}

// releaseOut writes the released text that no event carried in delta events
// of its own.
func (w *replyWriter) releaseOut() {
	for _, index := range w.check.order {
		output := w.check.outputs[index]
		if output.out == "" {
			continue
		}
		if output.deltas {
			w.out(w.deltaEvent(output, output.out))
		}
		output.released.WriteString(output.out)
		output.out = ""
	}
}

// deltaEvent is a delta event in the client's format that carries text of
// output.
func (w *replyWriter) deltaEvent(output *replyOutput, text string) []byte {
	var name string
	var data any
	switch w.format {
	case relaytypes.RelayFormatOpenAI:
		data = gin.H{"id": w.chunk.Get("id").Value(), "object": "chat.completion.chunk", "created": w.chunk.Get("created").Value(), "model": w.chunk.Get("model").Value(),
			"choices": []gin.H{{"index": output.index, "delta": gin.H{"content": text}, "finish_reason": nil}}}
	case relaytypes.RelayFormatOpenAIResponses:
		name = "response.output_text.delta"
		data = gin.H{"type": name, "item_id": output.itemID, "output_index": output.outputIndex, "content_index": output.contentIndex, "delta": text}
	case relaytypes.RelayFormatOpenAIRealtime:
		data = gin.H{"type": cmp.Or(output.deltaName, "response.output_text.delta"), "event_id": "event_" + common.GetUUID(), "response_id": output.responseID,
			"item_id": output.itemID, "output_index": output.outputIndex, "content_index": output.contentIndex, "delta": text}
	case relaytypes.RelayFormatClaude:
		name = "content_block_delta"
		data = gin.H{"type": name, "index": output.index, "delta": gin.H{"type": "text_delta", "text": text}}
	default:
		data = gin.H{"candidates": []gin.H{{"index": output.index, "content": gin.H{"role": "model", "parts": []gin.H{{"text": text}}}}}}
	}
	encoded, _ := common.Marshal(data)
	if w.format == relaytypes.RelayFormatOpenAIResponses && gjson.ValidBytes(encoded) {
		encoded = w.sequenceResponsesEvent(encoded)
	}
	if w.socket != nil {
		return encoded
	}
	if name != "" {
		return []byte("event: " + name + "\ndata: " + string(encoded) + "\n\n")
	}
	return []byte("data: " + string(encoded) + "\n\n")
}

func (w *replyWriter) sequenceResponsesEvent(data []byte) []byte {
	sequence := gjson.GetBytes(data, "sequence_number")
	if sequence.Type == gjson.Number {
		value := int(sequence.Int())
		if !w.responsesSequenceSeen || value > w.responsesSequence {
			w.responsesSequence, w.responsesSequenceSeen = value, true
			return data
		}
	}
	if w.responsesSequenceSeen {
		w.responsesSequence++
	} else {
		w.responsesSequence, w.responsesSequenceSeen = 0, true
	}
	if next, err := sjson.SetBytes(data, "sequence_number", w.responsesSequence); err == nil {
		return next
	}
	return data
}

// stopStream ends a stopped stream with an error event in the client's format
// and no more output. Canceling the request context ends the upstream attempt;
// the released partial answer remains available for settlement. On a WebSocket
// the session does both.
func (w *replyWriter) stopStream() {
	w.stopped, w.queue, w.buffer = true, nil, nil
	if w.info != nil {
		if w.info.StreamStatus == nil {
			w.info.StreamStatus = relaycommon.NewStreamStatus()
		}
		w.info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
		if w.mode == replyStream && w.check != nil {
			var released strings.Builder
			for _, index := range w.check.order {
				if output := w.check.outputs[index]; output != nil {
					released.WriteString(output.released.String())
				}
			}
			w.info.ReplyPluginStopped = true
			w.info.ReplyPluginReleasedText = released.String()
		}
	}
	if w.socket != nil {
		// The session ends the response and sends the error.
		w.sync()
		return
	}
	apiErr := w.stopError()
	if w.format == relaytypes.RelayFormatOpenAIResponses {
		openAIErr := apiErr.ToOpenAIError(common.UpstreamAddresses(w.c)...)
		sequenceNumber := w.nextResponsesSequenceNumber()
		code := openAIErr.Code
		if code == nil {
			code = "server_error"
		}
		var param any
		if openAIErr.Param != "" {
			param = openAIErr.Param
		}
		payload, _ := common.Marshal(relaydto.ResponsesErrorEvent{
			Type: "error", Code: code, Message: openAIErr.Message, Param: param, SequenceNumber: sequenceNumber,
		})
		_, _ = w.ResponseWriter.Write([]byte("event: error\ndata: " + string(payload) + "\n\n"))
	} else if w.format == relaytypes.RelayFormatClaude {
		encoded, _ := common.Marshal(replyErrorBody(w.c, w.format, apiErr))
		_, _ = w.ResponseWriter.Write([]byte("event: error\ndata: " + string(encoded) + "\n\n"))
	} else {
		encoded, _ := common.Marshal(replyErrorBody(w.c, w.format, apiErr))
		_, _ = w.ResponseWriter.Write([]byte("data: " + string(encoded) + "\n\ndata: [DONE]\n\n"))
	}
	w.ResponseWriter.Flush()
	w.sync()
	w.cancel()
}

// sync puts the steps and the record of the reply checks after the attempt's
// other entries on info, where the consume or error log reads them.
func (w *replyWriter) sync() {
	if w.info == nil {
		return
	}
	if w.recordAt < 0 {
		w.recordAt, w.stepAt = len(w.info.RequestPluginRecord), len(w.info.RequestPluginSteps)
	}
	w.info.RequestPluginRecord = append(w.info.RequestPluginRecord[:min(w.recordAt, len(w.info.RequestPluginRecord))], w.check.record()...)
	w.info.RequestPluginSteps = append(w.info.RequestPluginSteps[:min(w.stepAt, len(w.info.RequestPluginSteps))], auditSteps(Outcome{Steps: w.check.steps()})...)
}

// endStream ends the outputs of a stream: the instances read the rest of the
// text, and every event waiting goes out.
func (w *replyWriter) nextResponsesSequenceNumber() int {
	if w.responsesSequenceSeen {
		w.responsesSequence++
	} else {
		w.responsesSequence, w.responsesSequenceSeen = 0, true
	}
	return w.responsesSequence
}

func (w *replyWriter) endStream() {
	var batch []*replyOutput
	for _, index := range w.check.order {
		output := w.check.outputs[index]
		output.ended = true
		if !output.closed || output.pending != "" {
			batch = append(batch, output)
		}
	}
	if len(batch) > 0 && !w.check.run(batch) {
		w.stopStream()
		return
	}
	w.drain(true)
	if len(w.buffer) > 0 {
		w.check.markUnchecked()
		w.out(w.buffer)
		w.buffer = nil
	}
	w.sync()
}

// finish ends the checks of the attempt: an answer still waiting is checked
// and written, a stream's outputs end and its events go out. After a stop the
// writer stays in place and drops what the handler writes.
func (w *replyWriter) finish() {
	w.mu.Lock()
	switch w.mode {
	case replyWhole:
		w.finishWhole()
	case replyStream:
		if !w.stopped {
			w.endStream()
		}
	case replyUndecided:
		if w.status != 0 {
			w.ResponseWriter.WriteHeader(w.status)
			w.status = 0
		}
	}
	stopped := w.stopped
	w.mode = replyPassing
	w.mu.Unlock()
	if stopped {
		return
	}
	// A writer the handler put on top, such as the event stream's, stays;
	// this one then passes everything on.
	if w.c.Writer == gin.ResponseWriter(w) {
		w.c.Writer = w.ResponseWriter
	}
	w.c.Request = w.c.Request.WithContext(w.parent)
	w.cancel()
}
