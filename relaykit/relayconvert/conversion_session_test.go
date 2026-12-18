package relayconvert

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConversionSessionEmulatesChatStopForResponsesStream(t *testing.T) {
	session := NewConversionSession(nil)
	defer session.Close()

	request, err := session.Request(context.Background(), types.RelayFormatOpenAIResponses, &dto.GeneralOpenAIRequest{
		Model: "gpt-test",
		Stop:  []string{"<END>"},
	})
	require.NoError(t, err)
	require.Equal(t, types.RelayFormat(types.RelayFormatOpenAI), request.From)
	require.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), request.To)

	state, err := session.StreamState(types.RelayFormatOpenAIResponses, types.RelayFormatOpenAI, ResponseStreamOptions{})
	require.NoError(t, err)

	var output strings.Builder
	for _, delta := range []string{"visible<EN", "D>hidden output still billed"} {
		results, err := session.Stream(context.Background(), state, &dto.ResponsesStreamResponse{
			Type:  "response.output_text.delta",
			Delta: delta,
		})
		require.NoError(t, err)
		for _, result := range results {
			encoded, err := kitutil.Marshal(result.Value)
			require.NoError(t, err)
			output.Write(encoded)
		}
	}

	assert.Contains(t, output.String(), "visible")
	assert.NotContains(t, output.String(), "hidden")
	assert.NotContains(t, output.String(), "<END>")
}
