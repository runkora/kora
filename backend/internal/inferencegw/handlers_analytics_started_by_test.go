package inferencegw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

func getStartedBy(usage *mockInferenceUsageRepository, query string) *httptest.ResponseRecorder {
	logger := logging.NewLoggerWithOutput(io.Discard)
	c := &Controller{svc: &Service{usage: usage, logger: logger}, logger: logger}
	req := httptest.NewRequest(http.MethodGet, "/analytics/started-by"+query, nil)
	req = req.WithContext(token.WithClaims(req.Context(), makeClaims("t1", "admin-1", token.PrincipalTypeHuman, "")))
	w := httptest.NewRecorder()
	c.handleAnalyticsStartedBy(w, req)
	return w
}

// The read takes its tenant from the token and its window from days. People
// are named by display name, and the response has no email field.
func TestHandleAnalyticsStartedBy(t *testing.T) {
	usage := &mockInferenceUsageRepository{startedBy: []StartedByUsage{
		{UserID: "usr-1", DisplayName: "Dana Lee", RunCount: 14, RequestCount: 212, TotalTokens: 1840233, EstimatedCostUSD: 12.41},
	}}
	w := getStartedBy(usage, "?days=7&tenant_id=t2")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	var body AnalyticsStartedByResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.People) != 1 || body.People[0] != usage.startedBy[0] {
		t.Errorf("people = %+v", body.People)
	}
	if strings.Contains(w.Body.String(), "email") {
		t.Errorf("the response names an email: %s", w.Body)
	}
	if usage.startedByTenant != "t1" {
		t.Errorf("tenant = %q, want the token's", usage.startedByTenant)
	}
	if age := time.Since(usage.startedBySince); age < 7*24*time.Hour || age > 7*24*time.Hour+time.Minute {
		t.Errorf("window starts %s ago, want 7 days", age)
	}

	if w := getStartedBy(&mockInferenceUsageRepository{}, ""); strings.TrimSpace(w.Body.String()) != `{"people":[]}` {
		t.Errorf("empty read = %s, want an empty list", w.Body)
	}
	if w := getStartedBy(&mockInferenceUsageRepository{}, "?days=365"); w.Code != http.StatusBadRequest {
		t.Errorf("days=365 status = %d, want 400", w.Code)
	}
}
