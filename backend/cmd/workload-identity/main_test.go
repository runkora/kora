package main

import (
	"os"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestHelperRequiresOneProvider(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"workload-identity", "helper"}
	t.Setenv("TRUST_DOMAIN", "example.test")
	for _, tc := range []struct{ socket, issuer string }{
		{"", ""},
		{"unix:///spire/socket", "issuer:443"},
	} {
		t.Setenv("SPIFFE_ENDPOINT_SOCKET", tc.socket)
		t.Setenv("ISSUER_ADDR", tc.issuer)
		if err := run(logging.NewLogger()); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("expected invalid provider selection for %+v, got %v", tc, err)
		}
	}
}
