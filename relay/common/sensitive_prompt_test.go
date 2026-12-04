package common

import (
	"strings"
	"testing"

	"github.com/MoeForge/moego/regexp"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestApplySensitivePromptReplacementsOnlyChangesSystemPromptText(t *testing.T) {
	settings := hostdto.ChannelOtherSettings{
		SensitiveWordsReplace: map[string]string{
			"Claude Code": "Claude",
			"blocked":     "[redacted]",
		},
		SensitivePatternsReplace: []hostdto.SensitivePromptPatternReplacement{
			{Pattern: `(?i)secret-(\d+)`, Replacement: "id-$1"},
			{Pattern: `id-(\d+)`, Replacement: "token-$1"},
		},
	}

	tests := []struct {
		name     string
		protocol relayconvert.Protocol
		body     string
		want     map[string]string
	}{
		{
			name:     "chat system and developer content",
			protocol: relayconvert.ProtocolChat,
			body:     `{"messages":[{"role":"system","content":"Claude Code blocked secret-12"},{"role":"developer","content":[{"type":"text","text":"Claude Code blocked secret-34"}]},{"role":"user","content":"Claude Code blocked secret-56"},{"role":"assistant","content":"Claude Code blocked secret-78"}]}`,
			want: map[string]string{
				"messages.0.content":        "Claude [redacted] token-12",
				"messages.1.content.0.text": "Claude [redacted] token-34",
				"messages.2.content":        "Claude Code blocked secret-56",
				"messages.3.content":        "Claude Code blocked secret-78",
			},
		},
		{
			name:     "messages system prompt blocks",
			protocol: relayconvert.ProtocolMessages,
			body:     `{"system":[{"type":"text","text":"Claude Code blocked secret-12"}],"messages":[{"role":"user","content":[{"type":"text","text":"Claude Code blocked secret-34"}]}]}`,
			want: map[string]string{
				"system.0.text":             "Claude [redacted] token-12",
				"messages.0.content.0.text": "Claude Code blocked secret-34",
			},
		},
		{
			name:     "responses instructions and developer input",
			protocol: relayconvert.ProtocolResponses,
			body:     `{"instructions":"Claude Code blocked secret-12","input":[{"role":"developer","content":[{"type":"input_text","text":"Claude Code blocked secret-34"}]},{"role":"user","content":"Claude Code blocked secret-56"}]}`,
			want: map[string]string{
				"instructions":           "Claude [redacted] token-12",
				"input.0.content.0.text": "Claude [redacted] token-34",
				"input.1.content":        "Claude Code blocked secret-56",
			},
		},
		{
			name:     "Gemini system instruction parts",
			protocol: relayconvert.ProtocolGemini,
			body:     `{"systemInstruction":{"parts":[{"text":"Claude Code blocked secret-12"}]},"contents":[{"role":"user","parts":[{"text":"Claude Code blocked secret-34"}]}]}`,
			want: map[string]string{
				"systemInstruction.parts.0.text": "Claude [redacted] token-12",
				"contents.0.parts.0.text":        "Claude Code blocked secret-34",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ApplySensitivePromptReplacements([]byte(tt.body), tt.protocol, settings)
			require.NoError(t, err)
			for path, want := range tt.want {
				assert.Equal(t, want, gjson.GetBytes(got, path).String(), path)
			}
		})
	}
}

func TestApplySensitivePromptReplacementsLeavesUnsupportedProtocolUntouched(t *testing.T) {
	body := []byte(`{"instructions":"Claude Code"}`)
	settings := hostdto.ChannelOtherSettings{SensitiveWordsReplace: map[string]string{"Claude Code": "Claude"}}

	got, err := ApplySensitivePromptReplacements(body, relayconvert.Protocol("unknown"), settings)
	require.NoError(t, err)
	assert.Same(t, &body[0], &got[0])
}

func TestReplaceSensitivePromptTextBoundsExpansionAndPreservesRegexAnchors(t *testing.T) {
	settings := map[string]string{"a": strings.Repeat("b", 10)}
	_, err := replaceSensitivePromptText("aaaa", []string{"a"}, settings, nil, 16)
	require.ErrorIs(t, err, ErrSensitivePromptBodyTooLarge)

	anchored := sensitivePromptRegexReplacement{
		pattern:     regexp.MustCompile(`^`),
		replacement: "start-",
	}
	got, err := replaceSensitivePromptPattern("ab", anchored, 32)
	require.NoError(t, err)
	assert.Equal(t, "start-ab", got)
}

func TestApplySensitivePromptReplacementsBoundsEscapedJSONExpansion(t *testing.T) {
	body := []byte(`{"instructions":"plain"}`)
	settings := hostdto.ChannelOtherSettings{
		SensitiveWordsReplace: map[string]string{"plain": strings.Repeat("\n", 8)},
	}

	got, err := ApplySensitivePromptReplacements(body, relayconvert.ProtocolResponses, settings)
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("\n", 8), gjson.GetBytes(got, "instructions").String())

	tooLarge, err := replaceSensitivePromptText("plain", []string{"plain"}, map[string]string{"plain": strings.Repeat("x", 9)}, nil, 8)
	assert.Empty(t, tooLarge)
	require.ErrorIs(t, err, ErrSensitivePromptBodyTooLarge)
}
