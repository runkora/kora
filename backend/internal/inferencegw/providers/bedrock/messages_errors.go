package bedrock

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	openai "github.com/openai/openai-go/v3"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bifrostbridge"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

const (
	codeModelNotSupported = "MODEL_NOT_SUPPORTED"
	codeInvalidRequest    = "INVALID_REQUEST"
	codeProviderError     = "PROVIDER_ERROR"

	// unsupportedAPIMarker is in the 400 bedrock-runtime returns when a model
	// lacks the API, e.g. {"error":{"message":"The model 'zai.glm-5' does not
	// support the '/openai/v1/responses' API","type":"invalid_request_error",
	// "code":"validation_error"}}.
	unsupportedAPIMarker = "does not support the '/openai/v1/responses' API"
)

// errMessagesUnsupported refuses a model POST /v1/messages does not serve. It is
// not retryable and does not reject the request, so the router tries the next
// target.
func errMessagesUnsupported(model string) error {
	return &inferencegw.ConnectorError{
		Provider:  inferencegw.ProviderBedrock,
		Code:      codeModelNotSupported,
		Retryable: false,
		Underlying: fmt.Errorf(
			"model %q is not supported on the Anthropic Messages API endpoint; "+
				"use POST /v1/chat/completions for this model",
			model,
		),
	}
}

// isUnsupportedAPI matches only the 400 marker: a 404 stays MODEL_NOT_FOUND and
// 401/403 stay AUTH_FAILED, so a missing IAM grant never reads as an
// unsupported API.
func isUnsupportedAPI(apiErr *openai.Error) bool {
	return apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, unsupportedAPIMarker)
}

func mapBridgeError(err error) error {
	const provider = inferencegw.ProviderBedrock
	switch {
	case errors.Is(err, bifrostbridge.ErrConversion):
		return &inferencegw.ConnectorError{
			Provider:        provider,
			Code:            codeInvalidRequest,
			RequestRejected: true,
			Underlying:      err,
			ProviderMessage: "the request could not be converted for this model",
		}
	case errors.Is(err, bifrostbridge.ErrUpstream), errors.Is(err, bifrostbridge.ErrTruncated):
		return &inferencegw.ConnectorError{Provider: provider, Code: codeProviderError, Underlying: err}
	}
	if apiErr, ok := errors.AsType[*openai.Error](err); ok && isUnsupportedAPI(apiErr) {
		return &inferencegw.ConnectorError{
			Provider:        provider,
			Code:            codeModelNotSupported,
			HTTPStatus:      apiErr.StatusCode,
			Underlying:      fmt.Errorf("status %d: %s", apiErr.StatusCode, apiErr.Message),
			ProviderMessage: apiErr.Message,
		}
	}
	return convert.MapOpenAIError(provider, err)
}
