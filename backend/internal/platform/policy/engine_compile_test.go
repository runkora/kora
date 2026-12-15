package policy

import (
	"bytes"
	"context"
	"testing"

	"github.com/open-policy-agent/opa/v1/bundle"
)

// A bundle whose policy fails to compile is refused, and the tenant keeps the
// bundle it had.
func TestCompileBundle_FailureKeepsLoadedBundle(t *testing.T) {
	const broken = "package kora.authz\n\nallow if { 1 + \"a\" == 2 }\n"
	var buf bytes.Buffer
	if err := bundle.NewWriter(&buf).Write(bundle.Bundle{
		Data:    map[string]any{},
		Modules: []bundle.ModuleFile{{URL: "/policy/authz.rego", Path: "/policy/authz.rego", Raw: []byte(broken)}},
	}); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	ctx := context.Background()
	e := &engine{bundles: map[string]*tenantBundle{}}
	if err := e.compileBundle(ctx, "t1", testBundle(t, 1), `"v1"`); err != nil {
		t.Fatalf("compile good bundle: %v", err)
	}
	if err := e.compileBundle(ctx, "t1", buf.Bytes(), `"v2"`); err == nil {
		t.Fatal("compile of a broken policy succeeded, want an error")
	}
	if got := e.bundles["t1"].revision; got != `"v1"` {
		t.Errorf("revision after a failed compile = %s, want the loaded \"v1\"", got)
	}
	// The aborted write transaction leaves nothing held: the next compile succeeds.
	if err := e.compileBundle(ctx, "t1", testBundle(t, 2), `"v3"`); err != nil {
		t.Fatalf("compile after a failure: %v", err)
	}
}
