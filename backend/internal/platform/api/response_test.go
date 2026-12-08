package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

func TestJSON(t *testing.T) {
	logger := logging.NewLogger()

	tests := []struct {
		name       string
		status     int
		body       any
		wantStatus int
		wantHeader string
	}{
		{
			name:       "success response",
			status:     http.StatusOK,
			body:       map[string]string{"message": "success"},
			wantStatus: http.StatusOK,
			wantHeader: "application/json",
		},
		{
			name:       "created response",
			status:     http.StatusCreated,
			body:       map[string]any{"id": 123, "name": "test"},
			wantStatus: http.StatusCreated,
			wantHeader: "application/json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			ctx := context.Background()

			JSON(ctx, w, logger, tt.status, tt.body)

			if w.Code != tt.wantStatus {
				t.Errorf("JSON() status = %v, want %v", w.Code, tt.wantStatus)
			}

			if got := w.Header().Get("Content-Type"); got != tt.wantHeader {
				t.Errorf("JSON() Content-Type = %v, want %v", got, tt.wantHeader)
			}

			// Verify body can be decoded
			var result map[string]any
			if err := json.NewDecoder(w.Body).Decode(&result); err != nil {
				t.Errorf("JSON() body decode error: %v", err)
			}
		})
	}
}

// NoBody writes the status only: no Content-Type and no body, unlike JSON's "null".
func TestNoBody(t *testing.T) {
	for _, status := range []int{http.StatusAccepted, http.StatusNoContent, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			w := httptest.NewRecorder()
			NoBody(w, status)

			if w.Code != status {
				t.Errorf("NoBody() status = %v, want %v", w.Code, status)
			}
			if got := w.Header().Get("Content-Type"); got != "" {
				t.Errorf("NoBody() Content-Type = %q, want empty", got)
			}
			if w.Body.Len() != 0 {
				t.Errorf("NoBody() body = %q, want empty", w.Body.String())
			}
		})
	}
}

func TestErrorResponse(t *testing.T) {
	tests := []struct {
		name           string
		apiErr         *APIError
		underlyingErr  error
		wantLogLevel   string
		wantStatusCode int
		wantAppError   bool
		wantBodyMatch  map[string]any
	}{
		{
			name: "client error without underlying error",
			apiErr: &APIError{
				Code:       "invalid_input",
				Message:    "Invalid input provided",
				StatusCode: http.StatusBadRequest,
			},
			underlyingErr:  nil,
			wantLogLevel:   "warn",
			wantStatusCode: http.StatusBadRequest,
			wantBodyMatch: map[string]any{
				"code":    "invalid_input",
				"message": "Invalid input provided",
			},
		},
		{
			name: "not found error",
			apiErr: &APIError{
				Code:    "user_not_found",
				Message: "User not found",
				Details: map[string]any{
					"user_id": "123",
				},
				StatusCode: http.StatusNotFound,
			},
			underlyingErr:  fmt.Errorf("db: no rows"),
			wantLogLevel:   "warn",
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch: map[string]any{
				"code":    "user_not_found",
				"message": "User not found",
				"details": map[string]any{"user_id": "123"},
			},
		},
		{
			name: "server error with underlying error",
			apiErr: &APIError{
				Code:       "database_error",
				Message:    "Database error occurred",
				StatusCode: http.StatusInternalServerError,
			},
			underlyingErr:  fmt.Errorf("connection failed"),
			wantLogLevel:   "error",
			wantStatusCode: http.StatusInternalServerError,
			wantAppError:   true,
			wantBodyMatch: map[string]any{
				"code":    "database_error",
				"message": "Database error occurred",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			logger := logging.NewLogger()
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			ctx, span := provider.Tracer("test").Start(context.Background(), "GET /test")

			ErrorResponse(ctx, w, logger, tt.apiErr, tt.underlyingErr)
			span.End()

			var gotAppError bool
			for _, attr := range recorder.Ended()[0].Attributes() {
				if attr.Key == semconv.ErrorTypeKey {
					gotAppError = true
				}
			}
			if gotAppError != tt.wantAppError {
				t.Errorf("error.type set = %v, want %v", gotAppError, tt.wantAppError)
			}

			// Check status code
			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
			}

			// Check content type
			if ct := w.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want %q", ct, "application/json")
			}

			// Parse response body
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("failed to parse response body: %v", err)
			}

			// Verify expected fields
			for key, wantVal := range tt.wantBodyMatch {
				gotVal, exists := got[key]
				if !exists {
					t.Errorf("missing field %q in response", key)
					continue
				}

				// Compare using JSON marshaling for complex types
				wantJSON, _ := json.Marshal(wantVal)
				gotJSON, _ := json.Marshal(gotVal)
				if string(wantJSON) != string(gotJSON) {
					t.Errorf("field %q = %v, want %v", key, string(gotJSON), string(wantJSON))
				}
			}

			// Verify underlying error is NOT in response
			if _, exists := got["underlying_error"]; exists {
				t.Error("underlying error should not be in response")
			}
		})
	}
}

// maxBytesTestBody returns a request whose body raises a real *http.MaxBytesError.
func maxBytesTestBody(w http.ResponseWriter, body string, limit int64) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(body))
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return r
}

func TestClassifyDecodeError(t *testing.T) {
	type testStruct struct {
		Name string `json:"name"`
	}

	tests := []struct {
		name           string
		body           string
		limit          int64
		wantCode       string
		wantStatusCode int
	}{
		{
			name:           "oversized body maps to 413 payload_too_large",
			body:           `{"name":"this body exceeds the tiny limit below"}`,
			limit:          10,
			wantCode:       ErrCodePayloadTooLarge,
			wantStatusCode: http.StatusRequestEntityTooLarge,
		},
		{
			name:           "malformed JSON maps to 400 invalid_json",
			body:           `{"name":}`,
			limit:          1 << 20,
			wantCode:       ErrCodeInvalidJSON,
			wantStatusCode: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := maxBytesTestBody(w, tt.body, tt.limit)

			var dest testStruct
			err := DecodeBody(r, &dest)
			if err == nil {
				t.Fatal("DecodeBody() error = nil, want non-nil")
			}

			apiErr := ClassifyDecodeError(err)
			if apiErr.Code != tt.wantCode {
				t.Errorf("ClassifyDecodeError().Code = %q, want %q", apiErr.Code, tt.wantCode)
			}
			if apiErr.StatusCode != tt.wantStatusCode {
				t.Errorf("ClassifyDecodeError().StatusCode = %d, want %d", apiErr.StatusCode, tt.wantStatusCode)
			}
		})
	}
}

func TestClassifyReadError(t *testing.T) {
	tests := []struct {
		name           string
		body           string
		limit          int64
		wantCode       string
		wantStatusCode int
	}{
		{
			name:           "oversized body maps to 413 payload_too_large",
			body:           "this body is longer than the tiny limit below",
			limit:          10,
			wantCode:       ErrCodePayloadTooLarge,
			wantStatusCode: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := maxBytesTestBody(w, tt.body, tt.limit)

			_, err := io.ReadAll(r.Body)
			if err == nil {
				t.Fatal("io.ReadAll() error = nil, want non-nil")
			}

			apiErr := ClassifyReadError(err)
			if apiErr.Code != tt.wantCode {
				t.Errorf("ClassifyReadError().Code = %q, want %q", apiErr.Code, tt.wantCode)
			}
			if apiErr.StatusCode != tt.wantStatusCode {
				t.Errorf("ClassifyReadError().StatusCode = %d, want %d", apiErr.StatusCode, tt.wantStatusCode)
			}
		})
	}
}

func TestDecodeJSON(t *testing.T) {
	logger := logging.NewLogger()

	type testStruct struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	tests := []struct {
		name       string
		body       string
		wantOK     bool
		wantStatus int
	}{
		{
			name:       "valid JSON",
			body:       `{"name":"John","email":"john@example.com"}`,
			wantOK:     true,
			wantStatus: 0, // Not written
		},
		{
			name:       "invalid JSON",
			body:       `{"name":"John","email":}`,
			wantOK:     false,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "empty body",
			body:       ``,
			wantOK:     false,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(tt.body))
			w := httptest.NewRecorder()
			ctx := context.Background()

			var dest testStruct
			ok := DecodeJSON(ctx, r, w, logger, &dest)

			if ok != tt.wantOK {
				t.Errorf("DecodeJSON() ok = %v, want %v", ok, tt.wantOK)
			}

			if !tt.wantOK && w.Code != tt.wantStatus {
				t.Errorf("DecodeJSON() status = %v, want %v", w.Code, tt.wantStatus)
			}

			if tt.wantOK && (dest.Name != "John" || dest.Email != "john@example.com") {
				t.Errorf("DecodeJSON() dest = %+v, want {Name:John Email:john@example.com}", dest)
			}
		})
	}
}

// A read failure other than the size limit is a 400, not a 413.
func TestClassifyReadError_OtherFailure(t *testing.T) {
	_, err := io.ReadAll(iotest.ErrReader(errors.New("connection reset")))
	apiErr := ClassifyReadError(err)
	if apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != "invalid_request" {
		t.Errorf("ClassifyReadError() = %d %q, want 400 invalid_request", apiErr.StatusCode, apiErr.Code)
	}
}

func TestErrorResponse_RetryAfter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		wait  time.Duration
		want  string
		wantH bool
	}{
		{"whole seconds", 30 * time.Second, "30", true},
		{"rounded up", 1200 * time.Millisecond, "2", true},
		{"sub second is one", time.Millisecond, "1", true},
		{"none", 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			ErrorResponse(context.Background(), rec, logging.NewLoggerWithOutput(io.Discard),
				&APIError{Code: "LIMIT_EXCEEDED", Message: "m", StatusCode: http.StatusTooManyRequests, RetryAfter: tt.wait}, nil)
			if got := rec.Header().Get("Retry-After"); got != tt.want {
				t.Errorf("Retry-After = %q, want %q", got, tt.want)
			}
			if strings.Contains(rec.Body.String(), "RetryAfter") || strings.Contains(rec.Body.String(), "retry") {
				t.Errorf("body leaks the wait: %s", rec.Body.String())
			}
		})
	}
}

type quietErr struct{}

func (quietErr) Error() string { return "quiet" }
func (quietErr) Quiet() bool   { return true }

func TestIsQuiet(t *testing.T) {
	if !IsQuiet(fmt.Errorf("wrapped: %w", quietErr{})) {
		t.Error("a wrapped QuietError is not quiet")
	}
	if IsQuiet(errors.New("plain")) || IsQuiet(nil) {
		t.Error("a plain or nil error is quiet")
	}
}
