package bifrostbridge

import "errors"

var (
	// ErrTruncated means the stream ended without a terminal event.
	ErrTruncated = errors.New("upstream stream ended without a terminal event")
	// ErrUpstream means the upstream sent an error or failed event, or an event
	// that cannot be decoded.
	ErrUpstream = errors.New("upstream stream error")
	// ErrConversion means a request or event could not be converted.
	ErrConversion = errors.New("conversion failed")

	errNoRequest = errors.New("bifrost produced no responses request")
)
