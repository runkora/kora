package policy

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// A panic during a shared load fails that load with a short error and logs
// the stack once.
func TestLoadOnce_PanicFailsTheLoad(t *testing.T) {
	var logs bytes.Buffer
	e := newEngine("http://127.0.0.1:1", time.Hour, logging.NewLoggerWithOutput(&logs))
	panicking := func(context.Context, string) (bool, error) { panic("compile exploded") }

	_, err := e.loadOnce(context.Background(), "t1", panicking)
	if !errors.Is(err, errBundleLoadPanic) {
		t.Fatalf("loadOnce error = %v, want %v", err, errBundleLoadPanic)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("loadOnce error carries a stack: %q", err)
	}
	if got := logs.String(); strings.Count(got, "bundle load panicked") != 1 || !strings.Contains(got, "goroutine") {
		t.Errorf("logs = %s, want one panic entry with its stack", got)
	}
}

// cutOff counts only the caller's own context ending as a cut-off poll.
func TestCutOff(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	failed := errors.New("bundle endpoint returned 500")
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"wait ended by shutdown", cancelled, context.Canceled, true},
		{"load failed before shutdown", cancelled, failed, false},
		{"load succeeded before shutdown", cancelled, nil, false},
		{"cancellation from elsewhere", context.Background(), context.Canceled, false},
	} {
		if got := cutOff(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: cutOff = %t, want %t", tc.name, got, tc.want)
		}
	}
}
