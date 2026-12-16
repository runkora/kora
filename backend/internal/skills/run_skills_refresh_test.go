package skills

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// refreshEvaluator denies until Refresh runs, then allows when allowAfter is set.
type refreshEvaluator struct {
	policy.Evaluator
	refreshed  int
	checks     int
	allowAfter bool
	refreshErr error
}

func (r *refreshEvaluator) Check(context.Context, policy.CheckInput) (policy.Result, error) {
	r.checks++
	return policy.Result{Allow: r.refreshed > 0 && r.allowAfter, Reason: "no grant"}, nil
}

func (r *refreshEvaluator) Refresh(context.Context, string) error {
	r.refreshed++
	return r.refreshErr
}

func bundleClaims() *token.PlatformClaims {
	return &token.PlatformClaims{Kora: token.KoraClaims{TenantID: "t1", PrincipalType: token.PrincipalTypeAgent}}
}

func TestAuthorize_RefreshesOnDenial(t *testing.T) {
	eval := &refreshEvaluator{allowAfter: true}
	c := &BlobController{eval: eval, logger: discard()}
	if err := c.authorize(context.Background(), bundleClaims(), []string{"pdf"}); err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if eval.refreshed != 1 {
		t.Errorf("refreshes = %d, want 1", eval.refreshed)
	}
}

func TestAuthorize_StillDeniedAfterRefresh(t *testing.T) {
	eval := &refreshEvaluator{}
	c := &BlobController{eval: eval, logger: discard()}
	err := c.authorize(context.Background(), bundleClaims(), []string{"pdf"})
	if !errors.Is(err, ErrBundleForbidden) || !strings.Contains(err.Error(), "pdf") {
		t.Fatalf("err = %v, want ErrBundleForbidden naming pdf", err)
	}
	if eval.refreshed != 1 {
		t.Errorf("refreshes = %d, want 1", eval.refreshed)
	}
}

func TestAuthorize_RefreshFailureKeepsDenial(t *testing.T) {
	eval := &refreshEvaluator{allowAfter: true, refreshErr: errors.New("policy-service down")}
	c := &BlobController{eval: eval, logger: discard()}
	err := c.authorize(context.Background(), bundleClaims(), []string{"pdf"})
	if !errors.Is(err, ErrBundleForbidden) {
		t.Fatalf("err = %v, want ErrBundleForbidden", err)
	}
	if eval.checks != 1 {
		t.Errorf("checks = %d, want 1 (no re-check after a failed refresh)", eval.checks)
	}
}
