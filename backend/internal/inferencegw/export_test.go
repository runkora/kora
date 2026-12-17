package inferencegw

import "context"

// LoadTestCatalog loads virtual models into the engine for tests in the
// inferencegw_test package, which cannot build the unexported snapshot.
func LoadTestCatalog(r *RoutingEngine, vms []VirtualModel) {
	r.LoadVirtualCatalog(newTestSnap(vms, nil))
}

// WithTranslationMode sets a fidelity mode for converter tests, which cannot import this package's tests.
func WithTranslationMode(ctx context.Context, mode string) context.Context {
	return context.WithValue(ctx, fidelityKey{}, &fidelity{mode: mode})
}

// TranslationLosses returns the loss labels a request reported.
func TranslationLosses(ctx context.Context) []string {
	f := requestFidelity(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.losses
}
