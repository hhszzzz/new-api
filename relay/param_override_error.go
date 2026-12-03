package relay

import (
	"errors"
	"net/http"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	hosttypes "github.com/QuantumNous/new-api/types"
)

// newAPIErrorFromParamOverride classifies a param override failure by what
// triggered it. A condition that fails on the request's own value is a 400
// request error: it neither retries on other channels nor counts against the
// channel. Other failures come from the channel's override config, which
// fails for every request, and stay channel errors.
func newAPIErrorFromParamOverride(err error) *hosttypes.NewAPIError {
	if fixedErr, ok := relaycommon.AsParamOverrideReturnError(err); ok {
		return relaycommon.NewAPIErrorFromParamOverride(fixedErr)
	}
	var valueErr *relaycommon.ParamOverrideRequestValueError
	if errors.As(err, &valueErr) {
		return hosttypes.NewErrorWithStatusCode(err, hosttypes.ErrorCodeInvalidRequest, http.StatusBadRequest, hosttypes.ErrOptionWithSkipRetry())
	}
	return hosttypes.NewError(err, hosttypes.ErrorCodeChannelParamOverrideInvalid, hosttypes.ErrOptionWithSkipRetry())
}
