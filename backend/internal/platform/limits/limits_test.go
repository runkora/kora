package limits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestExceededError(t *testing.T) {
	err := fmt.Errorf("create agent: %w", &ExceededError{Limit: ConcurrentRuns, Max: 20, Current: 20})
	if !errors.Is(err, ErrLimitExceeded) {
		t.Error("a wrapped ExceededError matches ErrLimitExceeded")
	}
	var exceeded *ExceededError
	if !errors.As(err, &exceeded) || exceeded.Max != 20 {
		t.Errorf("errors.As = %+v", exceeded)
	}
	if got, want := exceeded.Error(), "the tenant limit of 20 concurrent runs is reached"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if errors.Is(errors.New("other"), ErrLimitExceeded) {
		t.Error("an unrelated error does not match")
	}
}

func TestWrite_RequestRateIs429(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(t.Context(), rec, logging.NewLoggerWithOutput(io.Discard), &ExceededError{Limit: RequestsPerMinute, Max: 600, Current: 600})

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "LIMIT_EXCEEDED") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestWrite(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(t.Context(), rec, logging.NewLoggerWithOutput(io.Discard), &ExceededError{Limit: Agents, Max: 20, Current: 20})

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var body struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "LIMIT_EXCEEDED" || api.ErrCodeLimitExceeded != "LIMIT_EXCEEDED" {
		t.Errorf("code = %q", body.Code)
	}
	if body.Message != "the tenant limit of 20 agents is reached" {
		t.Errorf("message = %q", body.Message)
	}
	if body.Details["limit"] != "agents" || body.Details["max"] != float64(20) || body.Details["current"] != float64(20) {
		t.Errorf("details = %v", body.Details)
	}
}

func TestCrossed(t *testing.T) {
	for _, tc := range []struct {
		name               string
		before, after, max int64
		want               []int
	}{
		{"below every level", 0, 4, 10, nil},
		{"first level", 4, 5, 10, []int{50}},
		{"exactly at a level", 7, 8, 10, []int{80}},
		{"last level", 9, 10, 10, []int{100}},
		{"several levels in one change", 0, 10, 10, []int{50, 80, 100}},
		{"staying at a level", 5, 5, 10, nil},
		{"falling crosses nothing", 10, 3, 10, nil},
		{"above the limit", 10, 11, 10, nil},
		{"a small limit", 0, 1, 1, []int{50, 80, 100}},
		{"a limit of 0 has no levels", 0, 1, 0, nil},
		{"a negative limit has no levels", 0, 1, -1, nil},
		{"integer exactness", 79, 80, 100, []int{80}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Crossed(tc.before, tc.after, tc.max); !slices.Equal(got, tc.want) {
				t.Errorf("Crossed(%d, %d, %d) = %v, want %v", tc.before, tc.after, tc.max, got, tc.want)
			}
		})
	}
}

// The event payload names the limits that have a running total and the same
// levels as this package. SandboxSize and RequestsPerMinute are left out
// because only a refusal names them, and no event is published for it.
func TestNamesMatchEventEnums(t *testing.T) {
	names := []string{Agents, Triggers, Roles, ConcurrentRuns, ConcurrentSandboxes}
	got := events.Enum("limit_name")
	slices.Sort(names)
	slices.Sort(got)
	if !slices.Equal(names, got) {
		t.Errorf("limit_name enum = %v, want %v", got, names)
	}
	var levels []string
	for _, l := range Levels {
		levels = append(levels, fmt.Sprint(l))
	}
	if !slices.Equal(levels, events.Enum("limit_level")) {
		t.Errorf("limit_level enum = %v, want %v", events.Enum("limit_level"), levels)
	}
}

func TestCheck(t *testing.T) {
	if err := Check(Agents, 3, 2); err != nil {
		t.Errorf("Check below the limit = %v", err)
	}
	err := Check(Agents, 3, 3)
	var exceeded *ExceededError
	if !errors.As(err, &exceeded) || exceeded.Limit != Agents || exceeded.Max != 3 || exceeded.Current != 3 {
		t.Errorf("Check at the limit = %v", err)
	}
	if !errors.Is(Check(Roles, 0, 0), ErrLimitExceeded) {
		t.Error("a limit of 0 refuses the first create")
	}
}

type recordingRecorder struct {
	seen []*ExceededError
	err  error
}

func (r *recordingRecorder) RecordLimitExceeded(_ context.Context, _ string, e *ExceededError) error {
	r.seen = append(r.seen, e)
	return r.err
}

// A refusal is recorded once, a failed write does not change the answer, and anything else is left alone.
func TestRecordRefusal(t *testing.T) {
	logger := logging.NewLoggerWithOutput(io.Discard)
	refusal := &ExceededError{Limit: Agents, Max: 2, Current: 2}

	rec := &recordingRecorder{}
	if !RecordRefusal(t.Context(), logger, rec, "acme", fmt.Errorf("create: %w", refusal)) {
		t.Error("a wrapped refusal is reported as a refusal")
	}
	if len(rec.seen) != 1 || rec.seen[0] != refusal {
		t.Errorf("recorded = %v, want the refusal", rec.seen)
	}

	failing := &recordingRecorder{err: errors.New("outbox down")}
	if !RecordRefusal(t.Context(), logger, failing, "acme", refusal) {
		t.Error("a refusal stands when its event cannot be written")
	}

	if RecordRefusal(t.Context(), logger, rec, "acme", errors.New("other")) || len(rec.seen) != 1 {
		t.Error("an error that is not a refusal is not recorded")
	}
	if RecordRefusal(t.Context(), logger, rec, "acme", nil) {
		t.Error("a nil error is not a refusal")
	}
	if !RecordRefusal(t.Context(), logger, nil, "acme", refusal) {
		t.Error("a nil recorder still reports the refusal")
	}
}

func TestExceededError_Dimension(t *testing.T) {
	err := &ExceededError{Limit: SandboxSize, Dimension: "memory", Max: 4 << 30, Current: 8 << 30, MaxText: "4Gi", CurrentText: "8Gi"}
	if got, want := err.Error(), "the tenant sandbox size limit for memory is 4Gi, and 8Gi is above it"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	rec := httptest.NewRecorder()
	Write(t.Context(), rec, logging.NewLoggerWithOutput(io.Discard), err)
	var body struct {
		Details map[string]any `json:"details"`
	}
	if jerr := json.Unmarshal(rec.Body.Bytes(), &body); jerr != nil {
		t.Fatal(jerr)
	}
	if body.Details["dimension"] != "memory" || body.Details["max_text"] != "4Gi" || body.Details["current_text"] != "8Gi" || body.Details["limit"] != "sandbox_size" {
		t.Errorf("details = %v", body.Details)
	}
}
