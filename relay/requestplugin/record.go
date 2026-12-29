package requestplugin

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/tidwall/gjson"
)

// Bounds of one public record entry.
const (
	maxRecordChanges   = 20
	maxRecordPathRunes = 256
)

// pluginName is the plugin name a log shows, in every locale it has.
func pluginName(meta jsplugin.Meta) map[string]string {
	if len(meta.NameI18n) > 0 {
		return maps.Clone(meta.NameI18n)
	}
	return map[string]string{"en": meta.Name}
}

// recorded reports an entry that changed the request or the answer, found
// something or stopped it, or looked at its attachments; the public record
// leaves out the others.
func recorded(entry relaycommon.RequestPluginRecord) bool {
	return len(entry.Changes) > 0 || entry.Headers != nil || entry.ReasoningEffort != "" ||
		len(entry.Media) > 0 || len(entry.Attachments) > 0 || entry.Masked > 0 || len(entry.Findings) > 0 ||
		len(entry.Notice) > 0 || entry.Rejected != nil || entry.Unchecked
}

// describeChanges lists the body changes of effects as users read them, the
// first 20 and the count of the rest. before and after are the body around
// the effects; they tell array items from object members.
func describeChanges(effects []requestpatch.Effect, before, after []byte, rawRead bool) ([]relaycommon.RequestPluginChange, int) {
	var changes []relaycommon.RequestPluginChange
	more := 0
	add := func(change relaycommon.RequestPluginChange) {
		if len(changes) == maxRecordChanges {
			more++
			return
		}
		changes = append(changes, change)
	}
	for _, effect := range effects {
		switch effect.Type {
		case requestpatch.EffectJSONPatch:
			for _, op := range effect.Ops {
				if op.Op == "test" {
					continue
				}
				change := relaycommon.RequestPluginChange{Op: op.Op, Path: dottedPath(op.Path, before, after), Pointer: op.Path}
				switch op.Op {
				case "move", "copy":
					change.From = dottedPath(op.From, before, after)
				case "add", "replace":
					describeValue(&change, op.Value, rawRead)
				}
				add(change)
			}
		case requestpatch.EffectTextReplace:
			for _, textChange := range effect.Changes {
				change := relaycommon.RequestPluginChange{Op: "replace", Path: dottedPath(textChange.Path, before, after), Pointer: textChange.Path, Type: "string"}
				length := utf8.RuneCountInString(textChange.Value)
				change.Length = &length
				add(change)
			}
		}
	}
	return changes, more
}

// describeBodyChanges lists, for logs, the fields that differ between before
// and after. It compares values only; the parameter override effect has no
// operation list to describe.
func describeBodyChanges(before, after []byte, rawRead bool) ([]relaycommon.RequestPluginChange, int) {
	var changes []relaycommon.RequestPluginChange
	more := 0
	add := func(change relaycommon.RequestPluginChange) {
		if len(changes) == maxRecordChanges {
			more++
			return
		}
		changes = append(changes, change)
	}
	beforeRoot := gjson.ParseBytes(before)
	afterRoot := gjson.ParseBytes(after)
	var diff func(pointer string, left, right gjson.Result, hasLeft, hasRight bool)
	diff = func(pointer string, left, right gjson.Result, hasLeft, hasRight bool) {
		if hasLeft && hasRight && equalJSONValues(left, right) {
			return
		}
		if !hasLeft || !hasRight {
			change := relaycommon.RequestPluginChange{Pointer: pointer, Path: dottedPath(pointer, before, after)}
			if hasLeft {
				change.Op = "remove"
			} else {
				change.Op = "add"
				describeValue(&change, json.RawMessage(right.Raw), rawRead)
			}
			add(change)
			return
		}
		if left.IsObject() && right.IsObject() {
			leftMembers := jsonObjectMembers(left)
			rightMembers := jsonObjectMembers(right)
			left.ForEach(func(key, _ gjson.Result) bool {
				name := key.Str
				rightValue, present := rightMembers[name]
				memberPointer := pointer + "/" + strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
				diff(memberPointer, leftMembers[name], rightValue, true, present)
				return true
			})
			right.ForEach(func(key, member gjson.Result) bool {
				name := key.Str
				if _, present := leftMembers[name]; present {
					return true
				}
				memberPointer := pointer + "/" + strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
				diff(memberPointer, gjson.Result{}, member, false, true)
				return true
			})
			return
		}
		if left.IsArray() && right.IsArray() && len(left.Array()) == len(right.Array()) {
			leftItems, rightItems := left.Array(), right.Array()
			for index := range leftItems {
				diff(pointer+"/"+strconv.Itoa(index), leftItems[index], rightItems[index], true, true)
			}
			return
		}
		change := relaycommon.RequestPluginChange{Op: "replace", Pointer: pointer, Path: dottedPath(pointer, before, after)}
		describeValue(&change, json.RawMessage(right.Raw), rawRead)
		add(change)
	}
	diff("", beforeRoot, afterRoot, true, true)
	return changes, more
}

func equalJSONValues(left, right gjson.Result) bool {
	if left.Type != right.Type {
		return false
	}
	switch left.Type {
	case gjson.String:
		return left.Str == right.Str
	case gjson.Number:
		return left.Raw == right.Raw
	case gjson.True, gjson.False, gjson.Null:
		return true
	}
	if left.IsObject() && right.IsObject() {
		leftMembers := jsonObjectMembers(left)
		rightMembers := jsonObjectMembers(right)
		if len(leftMembers) != len(rightMembers) {
			return false
		}
		for name, leftValue := range leftMembers {
			rightValue, present := rightMembers[name]
			if !present || !equalJSONValues(leftValue, rightValue) {
				return false
			}
		}
		return true
	}
	if left.IsArray() && right.IsArray() {
		leftItems, rightItems := left.Array(), right.Array()
		if len(leftItems) != len(rightItems) {
			return false
		}
		for index := range leftItems {
			if !equalJSONValues(leftItems[index], rightItems[index]) {
				return false
			}
		}
		return true
	}
	return false
}

func jsonObjectMembers(value gjson.Result) map[string]gjson.Result {
	members := map[string]gjson.Result{}
	value.ForEach(func(key, member gjson.Result) bool {
		members[key.Str] = member
		return true
	})
	return members
}

// describeValue omits string contents from public logs and shows only their
// type and length. Other short scalar values stay useful for diagnosing a
// request without exposing prompt text.
func describeValue(change *relaycommon.RequestPluginChange, raw []byte, _ bool) {
	value := gjson.ParseBytes(raw)
	length := 0
	switch {
	case value.Type == gjson.Number, value.Type == gjson.True, value.Type == gjson.False, value.Type == gjson.Null:
		change.Value = append([]byte(nil), value.Raw...)
		return
	case value.Type == gjson.String:
		change.Type, length = "string", utf8.RuneCountInString(value.Str)
	case value.IsArray():
		change.Type, length = "array", len(value.Array())
	default:
		change.Type = "object"
		value.ForEach(func(_, _ gjson.Result) bool {
			length++
			return true
		})
	}
	change.Length = &length
}

// dottedPath renders a JSON Pointer as a.b[1].c. An array item takes
// brackets: a token whose parent is an array in one of bodies, or, where no
// body has the parent, a token that is an index.
func dottedPath(pointer string, bodies ...[]byte) string {
	values := make([]gjson.Result, len(bodies))
	for index, body := range bodies {
		values[index] = gjson.ParseBytes(body)
	}
	var path strings.Builder
	for _, raw := range strings.Split(pointer, "/")[1:] {
		token := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		array, known := false, false
		for _, value := range values {
			if value.IsArray() || value.IsObject() {
				array, known = value.IsArray(), true
				break
			}
		}
		if !known {
			_, err := strconv.Atoi(token)
			array = token == "-" || err == nil
		}
		if array {
			path.WriteString("[" + token + "]")
		} else {
			if path.Len() > 0 {
				path.WriteByte('.')
			}
			path.WriteString(token)
		}
		for index, value := range values {
			values[index] = childOf(value, token)
		}
	}
	text := path.String()
	if utf8.RuneCountInString(text) > maxRecordPathRunes {
		text = string([]rune(text)[:maxRecordPathRunes])
	}
	return text
}

func childOf(value gjson.Result, token string) gjson.Result {
	var child gjson.Result
	switch {
	case value.IsArray():
		if index, err := strconv.Atoi(token); err == nil && index >= 0 {
			child = value.Get(token)
		}
	case value.IsObject():
		value.ForEach(func(key, member gjson.Result) bool {
			if key.Str == token {
				child = member
				return false
			}
			return true
		})
	}
	return child
}

// describeHeaders names the headers header.patch effects set and removed.
func describeHeaders(effects []requestpatch.Effect) *relaycommon.RequestPluginHeaderChange {
	var set, removed []string
	for _, effect := range effects {
		for name := range effect.Set {
			set = append(set, strings.ToLower(strings.TrimSpace(name)))
		}
		for _, name := range effect.Remove {
			removed = append(removed, strings.ToLower(strings.TrimSpace(name)))
		}
	}
	if len(set) == 0 && len(removed) == 0 {
		return nil
	}
	slices.Sort(set)
	slices.Sort(removed)
	return &relaycommon.RequestPluginHeaderChange{Set: slices.Compact(set), Remove: slices.Compact(removed)}
}
