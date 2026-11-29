package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/token"
)

func TestAuthorizeStart_DenialNamesScope(t *testing.T) {
	tests := []struct {
		name string
		at   AgentType
		want []string
	}{
		{"autonomous", AgentType{ID: "at-1", TenantID: "tenant-secret", Slug: "coder"}, []string{"agents:runs:coder:write", "agents:runs:write"}},
		{"delegated", AgentType{ID: "at-1", TenantID: "tenant-secret", Slug: "reviewer", IdentityMode: IdentityModeDelegated}, []string{"agents:runs:reviewer:write", "agents:runs:delegated:write"}},
		{"deleted", AgentType{ID: "at-1", TenantID: "tenant-secret", Slug: "coder", State: AgentTypeStateDeleted}, []string{"agents:runs:write"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, repo, _, _ := newTestService(t)
			repo.agentTypes[tt.at.ID] = &tt.at
			f.run.authz = NewAuthz(coversEvaluator{})
			ctx := withRunCallerCtx(context.Background(), "tenant-secret", "caller-subject")
			_, err := f.run.StartRun(ctx, StartRunRequest{AgentTypeID: tt.at.ID})
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("err = %v, want ErrForbidden", err)
			}
			var denied *runStartDeniedError
			if !errors.As(err, &denied) {
				t.Fatalf("err = %T, want *runStartDeniedError", err)
			}
			msg := denied.Message()
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message %q lacks %q", msg, w)
				}
			}
			for _, leak := range []string{"tenant-secret", "caller-subject"} {
				if strings.Contains(msg, leak) {
					t.Errorf("message %q leaks %q", msg, leak)
				}
			}
		})
	}
}

func TestHandleStartRun_DenialNamesScope(t *testing.T) {
	c, repo, _, _ := newTestControllerWithEval(t, coversEvaluator{})
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "coder")
	raw, _ := json.Marshal(StartRunRequest{AgentTypeID: at.ID})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withPrincipalCtx(req.Context(), "t1", token.PrincipalTypeService, "trigger:trig-1"))
	w := httptest.NewRecorder()
	c.handleStartRun(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403; body %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"forbidden"`) || !strings.Contains(body, "agents:runs:coder:write") {
		t.Errorf("body = %s, want code forbidden and the scope", body)
	}
}
