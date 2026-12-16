package inferencegw

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/api"
)

const lossHeader = "X-Kora-Translation-Loss"

type fidelityKey struct{}

// Only use during synchronous request setup, before writing headers.
type fidelity struct {
	mode    string
	header  http.Header
	ingress []string
}

func (c *Controller) translation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mode := strings.Join(r.Header.Values("X-Kora-Translation"), ",")
		switch mode {
		case "", "compatible", "strict", "best_effort":
		default:
			api.ErrorResponse(r.Context(), w, c.logger, api.BadRequestError("invalid_request", "X-Kora-Translation must be strict, compatible or best_effort", nil), nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), fidelityKey{}, &fidelity{mode: mode, header: w.Header()})))
	}
}

func requestFidelity(ctx context.Context) *fidelity {
	f, _ := ctx.Value(fidelityKey{}).(*fidelity)
	return f
}

func (f *fidelity) reset() {
	if f != nil {
		f.header.Del(lossHeader)
		if len(f.ingress) > 0 {
			f.header[http.CanonicalHeaderKey(lossHeader)] = slices.Clone(f.ingress)
		}
	}
}

// AllowTranslationLoss accepts only constant feature names, never request data.
func AllowTranslationLoss(ctx context.Context, feature string) bool {
	f := requestFidelity(ctx)
	if f == nil {
		return true
	}
	if !slices.Contains(f.header.Values(lossHeader), feature) {
		f.header.Add(lossHeader, feature)
	}
	return f.mode != "strict"
}

func allowUnknownTools(ctx context.Context) bool {
	f := requestFidelity(ctx)
	if f == nil || !AllowTranslationLoss(ctx, "unknown_tool") || f.mode != "best_effort" {
		return false
	}
	f.ingress = slices.Clone(f.header.Values(lossHeader))
	return true
}
