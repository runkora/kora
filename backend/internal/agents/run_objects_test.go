package agents

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/token"
)

// Only the egress gateway may report what a run created. Each object is recorded as observed on a run of the named tenant.
func TestHandleRecordRunObjects(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "bot"})
	seedRun(t, repo, Run{ID: "run-1", TenantID: "t-1", AgentTypeID: "at-1", State: RunStateActive})

	const pr = `{"kind":"pull_request","url":"https://github.com/o/r/pull/7","label":"PR #7","provider":"github",` +
		`"object":{"key":"github:github.com/o/r#7","kind":"pull_request","linkable":true}}`
	egress := principalClaims(token.PrincipalTypeSystem, "egress-gateway")
	for _, tc := range []struct {
		name   string
		claims *token.PlatformClaims
		body   string
		status int
	}{
		{"other system component", principalClaims(token.PrincipalTypeSystem, "tool-gateway"), `{"tenant":"t-1","objects":[` + pr + `]}`, http.StatusForbidden},
		{"another tenant's run", egress, `{"tenant":"t-2","objects":[` + pr + `]}`, http.StatusNotFound},
		{"no object", egress, `{"tenant":"t-1","objects":[{"kind":"link","url":"https://x.example","label":"x"}]}`, http.StatusBadRequest},
		{"origin set by the caller", egress, `{"tenant":"t-1","objects":[` + strings.Replace(pr, `"label"`, `"origin":"direct","label"`, 1) + `]}`, http.StatusBadRequest},
		{"none", egress, `{"tenant":"t-1","objects":[]}`, http.StatusBadRequest},
		{"recorded", egress, `{"tenant":"t-1","objects":[` + pr + `]}`, http.StatusAccepted},
	} {
		req := httptest.NewRequest(http.MethodPost, "/internal/runs/run-1/objects", strings.NewReader(tc.body))
		req.SetPathValue("id", "run-1")
		req = req.WithContext(token.WithClaims(req.Context(), tc.claims))
		w := httptest.NewRecorder()
		c.handleRecordRunObjects(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: status = %d, want %d; body %s", tc.name, w.Code, tc.status, w.Body.String())
		}
	}
	got := repo.runs["run-1"].Sources
	if len(got) != 1 || got[0].Origin != RunSourceObserved || got[0].Object.Key != "github:github.com/o/r#7" {
		t.Errorf("sources = %+v, want the pull request, observed", got)
	}
}
