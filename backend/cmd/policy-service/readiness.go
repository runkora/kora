package main

import (
	"net/http"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

// The API listener reports readiness. The authorization listener keeps its
// default liveness response so a database outage does not restart healthy pods.
type readiness struct {
	logger    logging.Logger
	published func() bool
}

func (readiness) GroupedBy() string                { return "/" }
func (readiness) Middleware() mw.MiddlewareHandler { return nil }
func (p readiness) Boot(mux *api.Mux) {
	mux.Handle("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if !p.published() {
			api.ErrorResponse(r.Context(), w, p.logger, api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "waiting for initial policy bundle", nil), nil)
			return
		}
		api.JSON(r.Context(), w, p.logger, http.StatusOK, map[string]string{"status": "ok"})
	})
}
