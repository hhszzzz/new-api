package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/replicate"
	"github.com/QuantumNous/new-api/relay/channel/siliconflow"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOutboundImageCountsUseProviderDefaultsAndRejectUnsupportedBatch(t *testing.T) {
	count, err := imageCountForOutboundRequest(nil)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "a request plugin that removes n leaves the provider's one-image default")

	count, err = imageCountForOutboundRequest(common.GetPointer(uint(3)))
	require.NoError(t, err)
	assert.Equal(t, 3, count)

	replicateCount, err := (&replicate.Adaptor{}).OutboundImageCount([]byte(`{"input":{}}`))
	require.NoError(t, err)
	require.NotNil(t, replicateCount)
	assert.EqualValues(t, 1, *replicateCount)

	replicateCount, err = (&replicate.Adaptor{}).OutboundImageCount([]byte(`{"input":{"num_outputs":3}}`))
	require.NoError(t, err)
	require.NotNil(t, replicateCount)
	assert.EqualValues(t, 3, *replicateCount)

	siliconFlow := &siliconflow.Adaptor{}
	for _, body := range []string{`{}`, `{"batch_size":1}`, `{"n":1}`} {
		count, err := siliconFlow.OutboundImageCount([]byte(body))
		require.NoError(t, err, body)
		require.NotNil(t, count)
		assert.EqualValues(t, 1, *count, body)
	}

	for _, body := range []string{`{"batch_size":2}`, `{"n":2}`} {
		_, err := siliconFlow.OutboundImageCount([]byte(body))
		require.Error(t, err, body)
	}

	request := dto.ImageRequest{N: common.GetPointer(uint(1))}
	converted, err := siliconFlow.ConvertImageRequest(&gin.Context{}, &relaycommon.RelayInfo{}, request)
	require.NoError(t, err)
	convertedJSON, err := common.Marshal(converted)
	require.NoError(t, err)
	assert.NotContains(t, string(convertedJSON), "batch_size")

	request.N = common.GetPointer(uint(2))
	_, err = siliconFlow.ConvertImageRequest(&gin.Context{}, &relaycommon.RelayInfo{}, request)
	require.Error(t, err)
}
