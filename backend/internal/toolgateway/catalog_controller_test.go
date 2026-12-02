package toolgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
	platformtoken "github.com/runkora/kora/backend/internal/platform/token"
)

// A server an Integration projects carries the Integration's name, and a standalone server carries none.
func TestHandleListServers_Integration(t *testing.T) {
	reg := &Registry{servers: []Server{
		{TenantID: "t1", Name: "github-example-org", Endpoint: "https://api.example.org/mcp", Integration: "github-example-org"},
		{TenantID: "t1", Name: "docs", Endpoint: "https://docs.example.org/mcp"},
	}, loaded: true}
	c := NewCatalogController(&memCatalog{}, reg, nil, logging.NewLogger())
	claims := &platformtoken.PlatformClaims{}
	claims.Kora.TenantID = "t1"
	req := httptest.NewRequest(http.MethodGet, "/servers", nil).WithContext(platformtoken.WithClaims(context.Background(), claims))
	w := httptest.NewRecorder()
	c.handleListServers(w, req)

	var body struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, s := range body.Servers {
		got[s["name"].(string)] = s["integration"]
	}
	if len(got) != 2 || got["github-example-org"] != "github-example-org" || got["docs"] != nil {
		t.Errorf("servers = %s, want integration only on the projected server", w.Body.String())
	}
}
