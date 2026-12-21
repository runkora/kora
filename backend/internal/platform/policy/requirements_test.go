package policy

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/open-policy-agent/opa/v1/bundle"
)

func TestScopesGrantRequirements(t *testing.T) {
	const (
		server = "mcp:ci:use"
		job    = "mcp:ci:job:use"
		issues = "connection:ci:issues:read"
		meta   = "connection:ci:metadata:read"
	)
	vocab := map[string]any{
		server: map[string]any{},
		job:    map[string]any{"requires": []string{issues}},
		issues: map[string]any{"requires": []string{meta}},
		meta:   map[string]any{},
	}
	// Change the caller's access between revisions of the same tenant.
	e := newTestEngine("", newFakeClock())
	for _, tt := range []struct {
		name     string
		held     []string
		proposed []string
		wantErr  error
	}{
		{"ordinary lookup", []string{server}, nil, nil},
		{"covered leaf missing requirement", []string{server}, []string{server}, ErrGrantRequirements},
		{"transitive requirement missing", []string{server, issues, "mcp:invoke"}, []string{job}, ErrGrantRequirements},
		{"tool missing gateway", []string{server, issues, meta}, []string{job}, ErrGrantRequirements},
		{"required access held directly", []string{server, issues, meta, "mcp:invoke"}, []string{job}, nil},
		{"required access covered by family", []string{server, "connection:ci:read", "mcp:invoke"}, []string{server}, nil},
		{"explicit names checked by issuer", []string{server}, []string{server, issues, meta}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := map[string]any{
				"kora":       map[string]any{"authz": map[string]any{"principal_all_scopes": tt.held}},
				"vocabulary": map[string]any{"scope_vocabulary": vocab},
			}
			var buf bytes.Buffer
			if err := bundle.NewWriter(&buf).Write(bundle.Bundle{Data: data}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.compileBundle(t.Context(), "t1", buf.Bytes(), tt.name, e.now()); err != nil {
				t.Fatal(err)
			}
			got, err := e.Scopes(t.Context(), ScopesInput{Claims: queryTestClaims(), GrantScopes: tt.proposed})
			if !errors.Is(err, tt.wantErr) || err == nil && !slices.Equal(got, tt.held) {
				t.Fatalf("Scopes = %v, err = %v, want held %v or err %v", got, err, tt.held, tt.wantErr)
			}
		})
	}
}

func TestBundleRequirements_Malformed(t *testing.T) {
	for _, invalid := range []any{nil, "x", map[string]any{"scope_vocabulary": map[string]any{"scope": map[string]any{"requires": "x"}}}} {
		if _, err := bundleRequirements(invalid); !errors.Is(err, ErrBundleVocabulary) {
			t.Fatalf("expected an error for invalid vocabulary %v", invalid)
		}
	}
}
