package policy

import (
	"context"
	"errors"
	"testing"
)

// A panic during a shared load fails that load with an error. An engine
// without an HTTP client panics on the fetch.
func TestLoadOnce_PanicFailsTheLoad(t *testing.T) {
	e := &engine{bundles: map[string]*tenantBundle{}}
	if _, err := e.loadOnce(context.Background(), "t1"); !errors.Is(err, errBundleLoadPanic) {
		t.Fatalf("loadOnce error = %v, want %v", err, errBundleLoadPanic)
	}
}
