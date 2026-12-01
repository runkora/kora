package triggers

import "testing"

// A source event names the Integration that owns the source, and a standalone source names none.
func TestNewSourceEntity_Integration(t *testing.T) {
	if got := newSourceEntity(&WebhookSource{ID: "s1", Integration: "github-example-org"}).Integration; got != "github-example-org" {
		t.Errorf("integration = %q, want github-example-org", got)
	}
	if got := newSourceEntity(&WebhookSource{ID: "s2"}).Integration; got != "" {
		t.Errorf("standalone integration = %q, want empty", got)
	}
}
