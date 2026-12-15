package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A panic during a shared load fails that load with an error that carries the
// stack. An engine without an HTTP client panics on the fetch.
func TestLoadOnce_PanicFailsTheLoad(t *testing.T) {
	e := &engine{bundles: map[string]*tenantBundle{}}
	_, err := e.loadOnce(context.Background(), "t1")
	if !errors.Is(err, errBundleLoadPanic) {
		t.Fatalf("loadOnce error = %v, want %v", err, errBundleLoadPanic)
	}
	if !strings.Contains(err.Error(), "loadBundle") {
		t.Errorf("loadOnce error carries no stack through loadBundle:\n%v", err)
	}
}
