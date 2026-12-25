package requestpatch

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decode(t *testing.T, text string) []Effect {
	t.Helper()
	effects, err := DecodeEffects([]byte(text))
	require.NoError(t, err)
	return effects
}

func TestApplyJSONPatchOperations(t *testing.T) {
	body := []byte(`{"b":1,"a":{"x":[1,2,3]},"long":12345678901234567890,"text":"é"}`)
	effects := decode(t, `[{"type":"json.patch","ops":[
		{"op":"test","path":"/a/x/1","value":2.0},
		{"op":"add","path":"/a/x/-","value":4},
		{"op":"add","path":"/a/x/0","value":0},
		{"op":"replace","path":"/b","value":{"nested":true}},
		{"op":"remove","path":"/a/x/1"},
		{"op":"copy","from":"/b","path":"/c"},
		{"op":"move","from":"/c/nested","path":"/d"},
		{"op":"add","path":"/slash~1name","value":"s"},
		{"op":"add","path":"/tilde~0name","value":"t"}
	]}]`)

	patched, _, err := Apply(body, http.Header{}, effects, nil)

	require.NoError(t, err)
	assert.Equal(t, `{"b":{"nested":true},"a":{"x":[0,2,3,4]},"long":12345678901234567890,"text":"é","c":{},"d":true,"slash/name":"s","tilde~name":"t"}`, string(patched))
}

// The body is written from its parsed text, so a patch changes only what it
// addresses: numbers keep their digits and members keep their order.
func TestApplyKeepsUntouchedTextExactly(t *testing.T) {
	body := []byte(`{"z":1.10,"y":1e3,"x":"a\/b"}`)
	patched, _, err := Apply(body, nil, decode(t, `[{"type":"json.patch","ops":[{"op":"add","path":"/w","value":1}]}]`), nil)
	require.NoError(t, err)
	assert.Equal(t, `{"z":1.10,"y":1e3,"x":"a\/b","w":1}`, string(patched))
}

func TestApplyFailuresAreAtomic(t *testing.T) {
	body := []byte(`{"a":1}`)
	header := http.Header{"X-Keep": {"1"}}
	for name, text := range map[string]string{
		"failed test":        `[{"type":"header.patch","set":{"X-New":"1"}},{"type":"json.patch","ops":[{"op":"add","path":"/b","value":2},{"op":"test","path":"/a","value":2}]}]`,
		"missing member":     `[{"type":"json.patch","ops":[{"op":"remove","path":"/missing"}]}]`,
		"replace missing":    `[{"type":"json.patch","ops":[{"op":"replace","path":"/missing","value":1}]}]`,
		"array out of range": `[{"type":"json.patch","ops":[{"op":"add","path":"/list","value":[]},{"op":"add","path":"/list/1","value":1}]}]`,
		"leading zero":       `[{"type":"json.patch","ops":[{"op":"add","path":"/list","value":[1]},{"op":"remove","path":"/list/00"}]}]`,
		"bad escape":         `[{"type":"json.patch","ops":[{"op":"remove","path":"/a~2"}]}]`,
		"no leading slash":   `[{"type":"json.patch","ops":[{"op":"remove","path":"a"}]}]`,
		"remove document":    `[{"type":"json.patch","ops":[{"op":"remove","path":""}]}]`,
		"move into itself":   `[{"type":"json.patch","ops":[{"op":"move","from":"/a","path":"/a/b"}]}]`,
		"protected header":   `[{"type":"json.patch","ops":[{"op":"add","path":"/b","value":2}]},{"type":"header.patch","set":{"Authorization":"x"}}]`,
	} {
		t.Run(name, func(t *testing.T) {
			effects := decode(t, text)
			patched, patchedHeader, err := Apply(body, header, effects, nil)
			require.Error(t, err)
			assert.Nil(t, patched)
			assert.Nil(t, patchedHeader)
			assert.Equal(t, `{"a":1}`, string(body))
			assert.Equal(t, http.Header{"X-Keep": {"1"}}, header)
		})
	}
}

func TestApplyHeaderPatch(t *testing.T) {
	header := http.Header{"X-Remove": {"1"}, "X-Keep": {"1"}}

	body, patched, err := Apply(nil, header, decode(t, `[{"type":"header.patch","set":{"X-Set":"yes"},"remove":["x-remove"]}]`), nil)

	require.NoError(t, err)
	assert.Nil(t, body)
	assert.Equal(t, http.Header{"X-Keep": {"1"}, "X-Set": {"yes"}}, patched)
	assert.Equal(t, "1", header.Get("X-Remove"), "the input header stays as it was")
}

func TestHeaderPatchRejectsProtectedHeaders(t *testing.T) {
	for _, name := range []string{
		"Authorization", "authorization", "Proxy-Authorization", "Cookie", "Host", "Content-Length", "Content-Type",
		"Content-Encoding", "Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate", "TE", "Trailer",
		"Transfer-Encoding", "Upgrade",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{name: "x"}}}, nil)
			require.ErrorContains(t, err, "is protected")
			_, _, err = Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Remove: []string{name}}}, nil)
			require.ErrorContains(t, err, "is protected")
		})
	}
}

func TestHeaderPatchHonorsCallerProtection(t *testing.T) {
	protected := func(name string) bool { return name == "X-Credential" }
	_, _, err := Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-Credential": "x"}}}, protected)
	require.ErrorContains(t, err, "is protected")
	_, patched, err := Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-Other": "x"}}}, protected)
	require.NoError(t, err)
	assert.Equal(t, "x", patched.Get("X-Other"))
}

func TestHeaderPatchRejectsInjection(t *testing.T) {
	_, _, err := Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-A": "a\r\nX-B: b"}}}, nil)
	require.ErrorContains(t, err, "invalid or oversized")
	_, _, err = Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X A": "a"}}}, nil)
	require.ErrorContains(t, err, "is invalid")
}

func TestHeaderPatchRejectsCaseDuplicateNames(t *testing.T) {
	_, _, err := Apply(nil, http.Header{}, []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-Mode": "first", "x-mode": "second"}}}, nil)
	require.ErrorContains(t, err, "refer to the same name")
}

func TestDecodeEffectsRejectsMalformedEffects(t *testing.T) {
	for name, text := range map[string]string{
		"not an array":      `{}`,
		"null effects":      `null`,
		"null item":         `[null]`,
		"unknown type":      `[{"type":"body.replace"}]`,
		"unknown member":    `[{"type":"json.patch","ops":[],"extra":1}]`,
		"duplicate type":    `[{"type":"json.patch","type":"header.patch","ops":[]}]`,
		"missing ops":       `[{"type":"json.patch"}]`,
		"null ops":          `[{"type":"json.patch","ops":null}]`,
		"object ops":        `[{"type":"json.patch","ops":{}}]`,
		"unknown op":        `[{"type":"json.patch","ops":[{"op":"merge","path":"/a"}]}]`,
		"op extra member":   `[{"type":"json.patch","ops":[{"op":"remove","path":"/a","value":1}]}]`,
		"missing value":     `[{"type":"json.patch","ops":[{"op":"add","path":"/a"}]}]`,
		"missing from":      `[{"type":"json.patch","ops":[{"op":"move","path":"/a"}]}]`,
		"set not strings":   `[{"type":"header.patch","set":{"X":1}}]`,
		"set null":          `[{"type":"header.patch","set":null}]`,
		"duplicate set key": `[{"type":"header.patch","set":{"X":"1","X":"2"}}]`,
		"remove a string":   `[{"type":"header.patch","remove":"X"}]`,
		"remove null":       `[{"type":"header.patch","remove":null}]`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeEffects([]byte(text))
			require.Error(t, err)
		})
	}
}

func TestJSONPatchRejectsAmbiguousDuplicateObjectMembers(t *testing.T) {
	for _, body := range []string{`{"a":1,"a":2}`, `{"":1,"":2}`, `{"nested":{"value":1,"value":2}}`} {
		t.Run(body, func(t *testing.T) {
			_, _, err := Apply([]byte(body), nil, decode(t, `[{"type":"json.patch","ops":[{"op":"add","path":"/new","value":true}]}]`), nil)
			require.ErrorContains(t, err, "duplicate member")
		})
	}
}

func TestDecodeTransformEffects(t *testing.T) {
	outbound := []string{EffectJSONPatch, EffectHeaderPatch, EffectMediaReencode}
	for name, tc := range map[string]struct {
		text    string
		allowed []string
		want    []Effect
		message string
	}{
		"reasoning.set": {
			text: `[{"type":"reasoning.set","effort":"high"},{"type":"reasoning.set","effort":"none","override":true}]`, allowed: []string{EffectReasoningSet},
			want: []Effect{{Type: EffectReasoningSet, Effort: "high"}, {Type: EffectReasoningSet, Effort: "none", Override: true}},
		},
		"media.reencode": {
			text: `[{"type":"media.reencode","media":0,"format":"auto"},{"type":"media.reencode","media":2,"format":"jpeg","quality":85,"maxSide":2048},{"type":"media.reencode","media":3,"format":"webp","maxSide":1024}]`, allowed: outbound,
			want: []Effect{{Type: EffectMediaReencode, Format: "auto"}, {Type: EffectMediaReencode, Media: 2, Format: "jpeg", Quality: 85, MaxSide: 2048}, {Type: EffectMediaReencode, Media: 3, Format: "webp", MaxSide: 1024}},
		},
		"patches decode as before": {
			text: `[{"type":"header.patch","set":{"X-A":"1"}},{"type":"json.patch","ops":[{"op":"remove","path":"/a"}]}]`, allowed: outbound,
			want: []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-A": "1"}}, {Type: EffectJSONPatch, Ops: []Operation{{Op: "remove", Path: "/a"}}}},
		},
		"no effect allowed, none given": {text: `[]`, want: []Effect{}},
		"type not allowed":              {text: `[{"type":"reasoning.set","effort":"high"}]`, allowed: outbound, message: `effects[0].type "reasoning.set" is not supported`},
		"nothing allowed":               {text: `[{"type":"header.patch"}]`, message: `effects[0].type "header.patch" is not supported`},
		"effort missing":                {text: `[{"type":"reasoning.set"}]`, allowed: []string{EffectReasoningSet}, message: "effects[0].effort must be a non-empty string of at most 32 characters"},
		"effort empty":                  {text: `[{"type":"reasoning.set","effort":""}]`, allowed: []string{EffectReasoningSet}, message: "effects[0].effort must be a non-empty string"},
		"effort too long":               {text: `[{"type":"reasoning.set","effort":"` + strings.Repeat("h", 33) + `"}]`, allowed: []string{EffectReasoningSet}, message: "effects[0].effort must be a non-empty string"},
		"override not a boolean":        {text: `[{"type":"reasoning.set","effort":"high","override":"yes"}]`, allowed: []string{EffectReasoningSet}, message: "effects[0].override must be a boolean"},
		"reasoning unknown member":      {text: `[{"type":"reasoning.set","effort":"high","budget":1}]`, allowed: []string{EffectReasoningSet}, message: `effects[0] has unknown member "budget"`},
		"media missing":                 {text: `[{"type":"media.reencode","format":"png"}]`, allowed: outbound, message: "effects[0].media must be a non-negative integer"},
		"media negative":                {text: `[{"type":"media.reencode","media":-1,"format":"png"}]`, allowed: outbound, message: "effects[0].media must be a non-negative integer"},
		"media fractional":              {text: `[{"type":"media.reencode","media":1.5,"format":"png"}]`, allowed: outbound, message: "effects[0].media must be a non-negative integer"},
		"format unknown":                {text: `[{"type":"media.reencode","media":0,"format":"gif"}]`, allowed: outbound, message: "effects[0].format must be auto, jpeg, png or webp"},
		"quality with webp":             {text: `[{"type":"media.reencode","media":0,"format":"webp","quality":80}]`, allowed: outbound, message: "effects[0].quality does not apply to webp"},
		"quality below 1":               {text: `[{"type":"media.reencode","media":0,"format":"jpeg","quality":0}]`, allowed: outbound, message: "effects[0].quality must be an integer from 1 to 100"},
		"quality above 100":             {text: `[{"type":"media.reencode","media":0,"format":"jpeg","quality":101}]`, allowed: outbound, message: "effects[0].quality must be an integer from 1 to 100"},
		"maxSide below 16":              {text: `[{"type":"media.reencode","media":0,"format":"png","maxSide":15}]`, allowed: outbound, message: "effects[0].maxSide must be an integer from 16 to 16384"},
		"maxSide above 16384":           {text: `[{"type":"media.reencode","media":0,"format":"png","maxSide":16385}]`, allowed: outbound, message: "effects[0].maxSide must be an integer from 16 to 16384"},
		"media unknown member":          {text: `[{"type":"media.reencode","media":0,"format":"png","width":10}]`, allowed: outbound, message: `effects[0] has unknown member "width"`},
	} {
		t.Run(name, func(t *testing.T) {
			effects, err := DecodeTransformEffects([]byte(tc.text), tc.allowed...)
			if tc.message != "" {
				require.ErrorContains(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, effects)
		})
	}
	_, err := DecodeEffects([]byte(`[{"type":"reasoning.set","effort":"high"}]`))
	require.ErrorContains(t, err, "is not supported", "prepareRequest keeps json.patch and header.patch only")
}

func TestEffectLimits(t *testing.T) {
	many := func(count int, item string) string {
		text := "["
		for index := range count {
			if index > 0 {
				text += ","
			}
			text += item
		}
		return text + "]"
	}
	_, err := DecodeEffects([]byte(many(MaxEffects, `{"type":"header.patch"}`)))
	require.NoError(t, err)
	_, err = DecodeEffects([]byte(many(MaxEffects+1, `{"type":"header.patch"}`)))
	require.ErrorContains(t, err, "must not exceed")
	operation := `{"op":"remove","path":"/a"}`
	_, err = DecodeEffects([]byte(`[{"type":"json.patch","ops":` + many(MaxOperations, operation) + `}]`))
	require.NoError(t, err)
	_, err = DecodeEffects([]byte(`[{"type":"json.patch","ops":` + many(MaxOperations+1, operation) + `}]`))
	require.ErrorContains(t, err, "must not exceed")
}

func TestJSONPatchNeedsJSONBody(t *testing.T) {
	_, _, err := Apply([]byte("plain text"), nil, decode(t, `[{"type":"json.patch","ops":[{"op":"add","path":"/a","value":1}]}]`), nil)
	require.ErrorContains(t, err, "needs a JSON body")
}

// Each copy of the root doubles the document: the patch fails once the
// document would pass the request body limit, before it is built.
func TestCopyStopsAtTheBodyLimit(t *testing.T) {
	limit := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = limit })
	body := []byte(`{"a":"` + strings.Repeat("x", 1000) + `"}`)
	ops := make([]string, 0, MaxOperations)
	for index := range MaxOperations {
		ops = append(ops, `{"op":"copy","from":"","path":"/k`+strconv.Itoa(index)+`"}`)
	}
	_, _, err := Apply(body, nil, decode(t, `[{"type":"json.patch","ops":[`+strings.Join(ops, ",")+`]}]`), nil)
	require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)

	patched, _, err := Apply(body, nil, decode(t, `[{"type":"json.patch","ops":[`+strings.Join(ops[:9], ",")+`]}]`), nil)
	require.NoError(t, err)
	assert.Greater(t, len(patched), 500_000)
}

func TestAddAndReplaceStopAtTheBodyLimit(t *testing.T) {
	limit := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = limit })
	padding := strings.Repeat("x", 1<<20)

	for name, operation := range map[string]string{
		"add":     `{"op":"add","path":"/padding","value":"` + padding + `"}`,
		"replace": `{"op":"replace","path":"/padding","value":"` + padding + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"padding":"short"}`)
			_, _, err := Apply(body, nil, decode(t, `[{"type":"json.patch","ops":[`+operation+`]}]`), nil)
			require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)
		})
	}
}

func TestDecodeTextReplaceAndParamOverrideEffects(t *testing.T) {
	allowed := []string{EffectTextReplace, EffectParamOverride, EffectJSONPatch}
	t.Run("text.replace", func(t *testing.T) {
		effects, err := DecodeTransformEffects([]byte(`[{"type":"text.replace","changes":[{"path":"/a","value":"new \"text\""},{"path":"/list/1","value":""}]}]`), allowed...)
		require.NoError(t, err)
		assert.Equal(t, []Effect{{Type: EffectTextReplace, Changes: []TextChange{
			{Path: "/a", Value: `new "text"`},
			{Path: "/list/1", Value: ""},
		}}}, effects)
	})
	t.Run("param.override", func(t *testing.T) {
		effects, err := DecodeTransformEffects([]byte(`[{"type":"param.override","override":{"operations":[{"path":"temperature","mode":"set","value":0.2}]}}]`), allowed...)
		require.NoError(t, err)
		require.Len(t, effects, 1)
		assert.Equal(t, EffectParamOverride, effects[0].Type)
		assert.JSONEq(t, `{"operations":[{"path":"temperature","mode":"set","value":0.2}]}`, string(effects[0].ParamOverride))
	})
	t.Run("prepareRequest keeps its own effects", func(t *testing.T) {
		_, err := DecodeEffects([]byte(`[{"type":"text.replace","changes":[{"path":"/a","value":"x"}]}]`))
		require.ErrorContains(t, err, "is not supported")
		_, err = DecodeEffects([]byte(`[{"type":"param.override","override":{}}]`))
		require.ErrorContains(t, err, "is not supported")
	})

	manyChanges := func(count int) string {
		parts := make([]string, count)
		for index := range parts {
			parts[index] = `{"path":"/f` + strconv.Itoa(index) + `","value":"x"}`
		}
		return `[{"type":"text.replace","changes":[` + strings.Join(parts, ",") + `]}]`
	}
	_, err := DecodeTransformEffects([]byte(manyChanges(MaxTextReplacements)), allowed...)
	require.NoError(t, err)
	_, err = DecodeTransformEffects([]byte(manyChanges(MaxTextReplacements+1)), allowed...)
	require.ErrorContains(t, err, "must not exceed 4096 entries")

	oversizedOverride := `[{"type":"param.override","override":{"pad":"` + strings.Repeat("x", MaxParamOverrideSize) + `"}}]`
	for name, tc := range map[string]struct {
		text    string
		message string
	}{
		"text.replace missing changes":  {`[{"type":"text.replace"}]`, "effects[0].changes must be an array"},
		"text.replace null changes":     {`[{"type":"text.replace","changes":null}]`, "effects[0].changes must be an array"},
		"text.replace object changes":   {`[{"type":"text.replace","changes":{}}]`, "effects[0].changes must be an array"},
		"text.replace null item":        {`[{"type":"text.replace","changes":[null]}]`, "effects[0].changes[0] must be an object"},
		"text.replace item extra":       {`[{"type":"text.replace","changes":[{"path":"/a","value":"x","extra":1}]}]`, `effects[0].changes[0] has unknown member "extra"`},
		"text.replace missing path":     {`[{"type":"text.replace","changes":[{"value":"x"}]}]`, "effects[0].changes[0].path must be a non-empty JSON Pointer"},
		"text.replace path no slash":    {`[{"type":"text.replace","changes":[{"path":"a","value":"x"}]}]`, "effects[0].changes[0].path must be a non-empty JSON Pointer"},
		"text.replace path empty":       {`[{"type":"text.replace","changes":[{"path":"","value":"x"}]}]`, "effects[0].changes[0].path must be a non-empty JSON Pointer"},
		"text.replace bad pointer":      {`[{"type":"text.replace","changes":[{"path":"/a~2","value":"x"}]}]`, "effects[0].changes[0].path"},
		"text.replace missing value":    {`[{"type":"text.replace","changes":[{"path":"/a"}]}]`, "effects[0].changes[0].value must be a string"},
		"text.replace number value":     {`[{"type":"text.replace","changes":[{"path":"/a","value":1}]}]`, "effects[0].changes[0].value must be a string"},
		"text.replace duplicate path":   {`[{"type":"text.replace","changes":[{"path":"/a","value":"x"},{"path":"/a","value":"y"}]}]`, `effects[0].changes[1].path "/a" is listed more than once`},
		"text.replace unknown member":   {`[{"type":"text.replace","changes":[],"extra":1}]`, `effects[0] has unknown member "extra"`},
		"param.override missing":        {`[{"type":"param.override"}]`, "effects[0].override must be a JSON object"},
		"param.override null":           {`[{"type":"param.override","override":null}]`, "effects[0].override must be a JSON object"},
		"param.override array":          {`[{"type":"param.override","override":[]}]`, "effects[0].override must be a JSON object"},
		"param.override string":         {`[{"type":"param.override","override":"x"}]`, "effects[0].override must be a JSON object"},
		"param.override unknown member": {`[{"type":"param.override","override":{},"extra":1}]`, `effects[0] has unknown member "extra"`},
		"param.override too large":      {oversizedOverride, "effects[0].override must not exceed 1048576 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeTransformEffects([]byte(tc.text), allowed...)
			require.ErrorContains(t, err, tc.message)
		})
	}
}

func TestApplyTextReplace(t *testing.T) {
	body := []byte(`{"z":"1","a":"2","b":"old","n":12345678901234567890,"slash/name":"old","list":["x","y"],"media":"[media:0]"}`)
	effects := decodeTransform(t, `[{"type":"text.replace","changes":[
		{"path":"/b","value":"new \"quote\"\nend"},
		{"path":"/a","value":"changed"},
		{"path":"/list/1","value":"z"},
		{"path":"/slash~1name","value":"ok"}
	]}]`, EffectTextReplace)
	patched, _, err := Apply(body, nil, effects, nil)
	require.NoError(t, err)
	assert.Equal(t, `{"z":"1","a":"changed","b":"new \"quote\"\nend","n":12345678901234567890,"slash/name":"ok","list":["x","z"],"media":"[media:0]"}`, string(patched))
}

func TestApplyTextReplaceChainsWithJSONPatch(t *testing.T) {
	body := []byte(`{"a":1}`)
	effects := decodeTransform(t, `[
		{"type":"json.patch","ops":[{"op":"add","path":"/added","value":"old"}]},
		{"type":"text.replace","changes":[{"path":"/added","value":"new"}]}
	]`, EffectJSONPatch, EffectTextReplace)
	patched, _, err := Apply(body, nil, effects, nil)
	require.NoError(t, err)
	assert.Equal(t, `{"a":1,"added":"new"}`, string(patched))

	effects = decodeTransform(t, `[
		{"type":"text.replace","changes":[{"path":"/a","value":"now string"}]},
		{"type":"json.patch","ops":[{"op":"replace","path":"/a","value":"patched"}]}
	]`, EffectJSONPatch, EffectTextReplace)
	patched, _, err = Apply([]byte(`{"a":"before"}`), nil, effects, nil)
	require.NoError(t, err)
	assert.Equal(t, `{"a":"patched"}`, string(patched))
}

func TestApplyTextReplaceFailuresAreAtomic(t *testing.T) {
	body := []byte(`{"a":"value","n":1,"obj":{},"list":["x"]}`)
	header := http.Header{"X-Keep": {"1"}}
	cases := map[string][]TextChange{
		"missing member":     {{Path: "/missing", Value: "x"}},
		"not a string":       {{Path: "/n", Value: "x"}},
		"object value":       {{Path: "/obj", Value: "x"}},
		"array out of range": {{Path: "/list/1", Value: "x"}},
		"array dash":         {{Path: "/list/-", Value: "x"}},
		"bad pointer":        {{Path: "/a~2", Value: "x"}},
		"root path":          {{Path: "", Value: "x"}},
		"one of many fails":  {{Path: "/a", Value: "changed"}, {Path: "/missing", Value: "x"}},
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			effects := []Effect{{Type: EffectHeaderPatch, Set: map[string]string{"X-New": "1"}}, {Type: EffectTextReplace, Changes: changes}}
			patched, patchedHeader, err := Apply(body, header, effects, nil)
			require.Error(t, err)
			assert.Nil(t, patched)
			assert.Nil(t, patchedHeader)
			assert.Equal(t, http.Header{"X-Keep": {"1"}}, header)
		})
	}

	t.Run("malformed body", func(t *testing.T) {
		_, _, err := Apply([]byte(`{"a":`), nil, []Effect{{Type: EffectTextReplace, Changes: []TextChange{{Path: "/a", Value: "x"}}}}, nil)
		require.ErrorContains(t, err, "needs a JSON body")
	})
	t.Run("duplicate object members", func(t *testing.T) {
		_, _, err := Apply([]byte(`{"a":"x","a":"y"}`), nil, []Effect{{Type: EffectTextReplace, Changes: []TextChange{{Path: "/a", Value: "z"}}}}, nil)
		require.ErrorContains(t, err, "duplicate member")
	})
	t.Run("body limit", func(t *testing.T) {
		limit := constant.MaxRequestBodyMB
		constant.MaxRequestBodyMB = 1
		t.Cleanup(func() { constant.MaxRequestBodyMB = limit })
		effects := []Effect{{Type: EffectTextReplace, Changes: []TextChange{{Path: "/padding", Value: strings.Repeat("x", 1<<20)}}}}
		_, _, err := Apply([]byte(`{"padding":"short"}`), nil, effects, nil)
		require.ErrorIs(t, err, common.ErrRequestBodyTooLarge)
	})
	t.Run("param.override is applied by the host", func(t *testing.T) {
		_, _, err := Apply(body, nil, []Effect{{Type: EffectParamOverride, ParamOverride: json.RawMessage(`{}`)}}, nil)
		require.ErrorContains(t, err, "applied by the request processing host")
	})
}

func decodeTransform(t *testing.T, text string, allowed ...string) []Effect {
	t.Helper()
	effects, err := DecodeTransformEffects([]byte(text), allowed...)
	require.NoError(t, err)
	return effects
}
