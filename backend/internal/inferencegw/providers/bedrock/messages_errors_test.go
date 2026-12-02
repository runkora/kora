package bedrock

import (
	"context"
	"errors"
	"fmt"
	"testing"

	openai "github.com/openai/openai-go/v3"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bifrostbridge"
)

func TestMapBridgeError(t *testing.T) {
	t.Parallel()
	const marker = "The model 'zai.glm-5' does not support the '/openai/v1/responses' API"
	tests := []struct {
		name      string
		err       error
		code      string
		retryable bool
		rejected  bool
	}{
		{"unsupported API", &openai.Error{StatusCode: 400, Message: marker}, "MODEL_NOT_SUPPORTED", false, false},
		{"other 400", &openai.Error{StatusCode: 400, Message: "Missing required parameter: 'input'."}, "INVALID_REQUEST", false, true},
		{"404 with the marker", &openai.Error{StatusCode: 404, Message: marker}, "MODEL_NOT_FOUND", false, false},
		{"401", &openai.Error{StatusCode: 401, Message: "invalid credentials"}, "AUTH_FAILED", false, false},
		{"403", &openai.Error{StatusCode: 403, Message: "zai.glm-5.3 is not available for this account."}, "AUTH_FAILED", false, false},
		{"403 with the marker", &openai.Error{StatusCode: 403, Message: marker}, "AUTH_FAILED", false, false},
		{"429", &openai.Error{StatusCode: 429, Message: "slow down"}, "THROTTLED", true, false},
		{"503", &openai.Error{StatusCode: 503, Message: "unavailable"}, "PROVIDER_UNAVAILABLE", true, false},
		{"wrapped conversion error", fmt.Errorf("%w: boom", bifrostbridge.ErrConversion), "INVALID_REQUEST", false, true},
		{"upstream failure event", fmt.Errorf("%w: boom", bifrostbridge.ErrUpstream), "PROVIDER_ERROR", false, false},
		{"truncated stream", bifrostbridge.ErrTruncated, "PROVIDER_ERROR", false, false},
		{"canceled", context.Canceled, "CANCELED", false, false},
		{"unknown", errors.New("connection reset"), "UNKNOWN", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ce := connError(t, mapBridgeError(tc.err))
			if ce.Code != tc.code || ce.Retryable != tc.retryable || ce.RequestRejected != tc.rejected {
				t.Errorf("error = code %s retryable %v rejected %v, want %s %v %v", ce.Code, ce.Retryable, ce.RequestRejected, tc.code, tc.retryable, tc.rejected)
			}
		})
	}
}

func TestMapBridgeError_UnsupportedKeepsStatusAndMessage(t *testing.T) {
	t.Parallel()
	const message = "The model 'zai.glm-5' does not support the '/openai/v1/responses' API"
	ce := connError(t, mapBridgeError(&openai.Error{StatusCode: 400, Message: message}))
	if ce.HTTPStatus != 400 || ce.ProviderMessage != message || ce.Provider != inferencegw.ProviderBedrock {
		t.Errorf("error = %+v", ce)
	}
}

func TestErrMessagesUnsupported(t *testing.T) {
	t.Parallel()
	ce := connError(t, errMessagesUnsupported("us.zai.glm-5"))
	if ce.Code != "MODEL_NOT_SUPPORTED" || ce.Retryable || ce.RequestRejected || ce.Provider != inferencegw.ProviderBedrock {
		t.Errorf("error = %+v", ce)
	}
}
