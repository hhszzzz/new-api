package openai

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// toolCallIndexNormalizer repairs an upstream Chat Completions stream whose
// tool-call `index` does not identify a call uniquely.
//
// The OpenAI contract is that every parallel call owns a distinct index and all
// of its fragments (name, then arguments) carry that same index. Some
// OpenAI-compatible relays instead key parallel calls by function name: two
// parallel calls to the same tool share one index, and the second call starts a
// fresh argument object with no id and no name. Downstream conversion then
// concatenates both argument objects under one tool_use block, and clients such
// as Claude Code and Codex reject `{"a":1}{"b":2}` as unparsable JSON.
//
// The normalizer runs on parsed chat chunks before any downstream conversion,
// so every client protocol benefits from the repair. It assigns one logical
// index per call:
//   - a fragment whose slot holds a complete JSON value and opens another
//     object/array begins a parallel call in that slot, inheriting its name;
//   - a fragment with an id continues the call registered for that id;
//   - a different id or name opens a new call;
//   - every other fragment continues the slot's active call.
//
// A split call receives an explicit id and type so native Chat Completions
// passthrough clients see two well-formed calls as well.
type toolCallIndexNormalizer struct {
	// nextIndex is the next free logical index.
	nextIndex int
	// callByID maps an upstream id to its logical index.
	callByID map[string]int
	// activeBySlot maps one upstream tool-call slot (choice + upstream index)
	// to the call currently collecting fragments there.
	activeBySlot map[toolCallSlot]*toolCallState
}

type toolCallSlot struct {
	choiceIndex   int
	upstreamIndex int
}

// toolCallState tracks one upstream tool-call slot between deltas.
type toolCallState struct {
	logicalIndex int
	id           string
	name         string
	// argumentText is everything received for the current JSON value.
	argumentText string
	// depth is the current nesting depth; 0 with sawValue set means the
	// current value is complete.
	depth    int
	inString bool
	escaped  bool
	sawValue bool
}

// startsParallelCall reports whether a fragment begins a parallel call that
// reused this slot: the slot's value is complete, the fragment opens another
// JSON object/array, and its id/name do not contradict the slot's identity. A
// different id or name is a regular new-call signal resolved beforehand.
func (s *toolCallState) startsParallelCall(incomingID, incomingName, arguments string) bool {
	if s == nil || s.depth != 0 || !s.sawValue {
		return false
	}
	if incomingID != "" && s.id != "" && incomingID != s.id {
		return false
	}
	if incomingName != "" && s.name != "" && incomingName != s.name {
		return false
	}
	opening := strings.TrimSpace(arguments)
	if opening == "" || (opening[0] != '{' && opening[0] != '[') {
		return false
	}
	return kitutil.Valid([]byte(s.argumentText))
}

// appendArguments records one argument fragment and advances the JSON walker.
func (s *toolCallState) appendArguments(fragment string) {
	s.argumentText += fragment
	for _, char := range fragment {
		if s.inString {
			switch {
			case s.escaped:
				s.escaped = false
			case char == '\\':
				s.escaped = true
			case char == '"':
				s.inString = false
			}
			continue
		}
		switch char {
		case '"':
			s.inString = true
			s.sawValue = true
		case '{', '[':
			s.depth++
			s.sawValue = true
		case '}', ']':
			if s.depth > 0 {
				s.depth--
			}
			s.sawValue = true
		case ' ', '\t', '\r', '\n':
		default:
			s.sawValue = true
		}
	}
}

// rewriteStreamChunk normalizes one raw chat SSE payload. Chunks without tool
// calls and chunks whose indexes were already unique are returned as is, so
// streaming stays allocation-light on the hot path.
func (n *toolCallIndexNormalizer) rewriteStreamChunk(raw string) string {
	if n == nil || !strings.Contains(raw, `"tool_calls"`) {
		return raw
	}
	var chunk dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(raw, &chunk); err != nil {
		return raw
	}
	if !n.normalizeChunk(&chunk) {
		return raw
	}
	encoded, err := kitutil.Marshal(&chunk)
	if err != nil {
		return raw
	}
	return string(encoded)
}

// normalizeChunk rewrites the tool-call indexes of a parsed chat chunk in place
// and reports whether anything changed, so callers only re-encode chunks that
// were actually repaired.
func (n *toolCallIndexNormalizer) normalizeChunk(chunk *dto.ChatCompletionsStreamResponse) bool {
	if n == nil || chunk == nil {
		return false
	}
	changed := false
	for choiceIndex := range chunk.Choices {
		choice := &chunk.Choices[choiceIndex]
		if n.normalizeDelta(choice.Index, &choice.Delta) {
			changed = true
		}
	}
	return changed
}

// normalizeDelta normalizes the tool calls of one choice delta.
func (n *toolCallIndexNormalizer) normalizeDelta(choiceIndex int, delta *dto.ChatCompletionsStreamResponseChoiceDelta) bool {
	if n == nil || delta == nil || len(delta.ToolCalls) == 0 {
		return false
	}
	if n.callByID == nil {
		n.callByID = make(map[string]int)
	}
	if n.activeBySlot == nil {
		n.activeBySlot = make(map[toolCallSlot]*toolCallState)
	}
	changed := false
	for position := range delta.ToolCalls {
		call := &delta.ToolCalls[position]
		upstreamIndex := position
		if call.Index != nil && *call.Index >= 0 {
			upstreamIndex = *call.Index
		}
		logicalIndex := n.resolveIndex(choiceIndex, upstreamIndex, call)
		if call.Index == nil || *call.Index != logicalIndex {
			call.SetIndex(logicalIndex)
			changed = true
		}
	}
	return changed
}

// resolveIndex assigns the logical index for one fragment.
func (n *toolCallIndexNormalizer) resolveIndex(choiceIndex, upstreamIndex int, call *dto.ToolCallResponse) int {
	slot := toolCallSlot{choiceIndex: choiceIndex, upstreamIndex: upstreamIndex}
	incomingID := strings.TrimSpace(call.ID)
	incomingName := strings.TrimSpace(call.Function.Name)
	active := n.activeBySlot[slot]

	// A complete value followed by another JSON object/array is a parallel
	// call reusing the slot. This outranks id continuity: a well-formed call
	// owns exactly one argument value, so a repeated id arriving with a fresh
	// value is the upstream fault, not a continuation.
	if active.startsParallelCall(incomingID, incomingName, call.Function.Arguments) {
		return n.beginCall(slot, call, active)
	}

	// A known id always selects its call, even when the upstream moved it to
	// another slot.
	if incomingID != "" {
		if logical, exists := n.callByID[incomingID]; exists {
			if active == nil || active.logicalIndex != logical {
				active = &toolCallState{logicalIndex: logical, id: incomingID}
				n.activeBySlot[slot] = active
			}
			n.observe(active, call)
			return logical
		}
	}

	if active == nil {
		return n.beginCall(slot, call, nil)
	}

	// A different id reuses the slot for a genuinely new call. Some relays omit
	// the repeated function name on that frame, so it inherits the slot's name.
	if incomingID != "" && active.id != "" && incomingID != active.id {
		return n.beginCall(slot, call, active)
	}

	// A different name in a slot whose call is already named starts a new call.
	if incomingName != "" && active.name != "" && incomingName != active.name {
		return n.beginCall(slot, call, nil)
	}

	n.observe(active, call)
	return active.logicalIndex
}

// beginCall opens the next logical call in a slot. A split call (previously
// active call supplied) inherits its function name, and any call without its
// own id gets a synthesized one so downstream protocols and native clients see
// well-formed parallel calls.
func (n *toolCallIndexNormalizer) beginCall(slot toolCallSlot, call *dto.ToolCallResponse, previous *toolCallState) int {
	logical := n.nextIndex
	n.nextIndex++
	if call.ID == "" || (previous != nil && call.ID == previous.id) {
		call.ID = "call_" + strings.ReplaceAll(common.GetUUID(), "-", "")
	}
	if call.Type == nil {
		call.Type = "function"
	}
	if strings.TrimSpace(call.Function.Name) == "" && previous != nil {
		call.Function.Name = previous.name
	}
	state := &toolCallState{logicalIndex: logical}
	n.activeBySlot[slot] = state
	n.observe(state, call)
	return logical
}

// observe records a fragment's identity and arguments on its call.
func (n *toolCallIndexNormalizer) observe(state *toolCallState, call *dto.ToolCallResponse) {
	if state.id == "" {
		if id := strings.TrimSpace(call.ID); id != "" {
			state.id = id
			n.callByID[id] = state.logicalIndex
		}
	}
	if state.name == "" {
		state.name = strings.TrimSpace(call.Function.Name)
	}
	if call.Function.Arguments != "" {
		state.appendArguments(call.Function.Arguments)
	}
}
