package inferencegw

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/runkora/kora/backend/internal/platform/api"
)

const lossHeader = "X-Kora-Translation-Loss"

type fidelityKey struct{}

// Messages may be generating on another goroutine when the handler commits.
type fidelity struct {
	mode    string
	mu      sync.Mutex
	losses  []string
	ingress []string
}

func (c *Controller) translation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mode := strings.ToLower(strings.TrimSpace(strings.Join(r.Header.Values("X-Kora-Translation"), ",")))
		switch mode {
		case "", "compatible", "strict", "best_effort":
		default:
			api.ErrorResponse(r.Context(), w, c.logger, api.BadRequestError("invalid_request", "X-Kora-Translation must be strict, compatible or best_effort", nil), nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), fidelityKey{}, &fidelity{mode: mode})))
	}
}

func requestFidelity(ctx context.Context) *fidelity {
	f, _ := ctx.Value(fidelityKey{}).(*fidelity)
	return f
}

func (f *fidelity) reset() {
	if f != nil {
		f.mu.Lock()
		f.losses = slices.Clone(f.ingress)
		f.mu.Unlock()
	}
}

// Only the HTTP handler publishes the snapshot. Later attempts cannot
// mutate headers already committed by a keepalive.
func publishLosses(ctx context.Context, w http.ResponseWriter) {
	if f := requestFidelity(ctx); f != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.losses) > 0 {
			w.Header()[http.CanonicalHeaderKey(lossHeader)] = slices.Clone(f.losses)
		}
	}
}

// AllowTranslationLoss accepts only constant feature names, never request data.
func AllowTranslationLoss(ctx context.Context, feature string) bool {
	f := requestFidelity(ctx)
	if f == nil {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Contains(f.losses, feature) {
		f.losses = append(f.losses, feature)
	}
	return f.mode != "strict"
}

func allowUnknownTools(ctx context.Context) bool {
	f := requestFidelity(ctx)
	if f == nil || !AllowTranslationLoss(ctx, "unknown_tool") || f.mode != "best_effort" {
		return false
	}
	f.mu.Lock()
	f.ingress = slices.Clone(f.losses)
	f.mu.Unlock()
	return true
}
