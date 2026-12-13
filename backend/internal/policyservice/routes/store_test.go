package routes

import (
	"fmt"
	"slices"
	"testing"
)

// TestStore_RoutesForTenantKeepsTablesApart: the rego gives global routes
// precedence, so the tenant bundle must carry them separately.
func TestStore_RoutesForTenantKeepsTablesApart(t *testing.T) {
	s := NewStore()
	s.Replace([]*Registration{
		{Service: "global", Routes: []RouteScope{{PathPrefix: "/g", Method: "GET"}}},
		{Service: "svc", TenantID: "t1", Routes: []RouteScope{{PathPrefix: "/t1", Method: "GET"}}},
		{Service: "svc", TenantID: "t2", Routes: []RouteScope{{PathPrefix: "/t2", Method: "GET"}}},
	})

	tests := []struct {
		tenant         string
		wantGlobal     string
		wantTenantLen  int
		wantTenantPath string
	}{
		{"t1", "/g", 1, "/t1"},
		{"none", "/g", 0, ""},
	}
	for _, tc := range tests {
		global, tenant := s.RoutesForTenant(tc.tenant)
		if len(global) != 1 || global[0].PathPrefix != tc.wantGlobal {
			t.Errorf("%s: global = %+v", tc.tenant, global)
		}
		if tenant == nil || len(tenant) != tc.wantTenantLen || (tc.wantTenantLen == 1 && tenant[0].PathPrefix != tc.wantTenantPath) {
			t.Errorf("%s: tenant = %+v", tc.tenant, tenant)
		}
	}
}

// TestStore_KeepsTableOrder pins the route order to the snapshot order. Every
// replica loads the table in one order and must compile the same bytes. Twenty
// global registrations in reverse name order make a map-ordered store fail.
// Service "a" registers both globally and for t1, and each lands in its own table.
func TestStore_KeepsTableOrder(t *testing.T) {
	var regs []*Registration
	var wantGlobal []string
	for i := 19; i >= 0; i-- {
		prefix := fmt.Sprintf("/svc-%02d", i)
		regs = append(regs, &Registration{Service: prefix[1:], Routes: []RouteScope{{PathPrefix: prefix, Method: "GET"}}})
		wantGlobal = append(wantGlobal, prefix)
	}
	regs = append(regs,
		&Registration{Service: "a", TenantID: "t1", Routes: []RouteScope{{PathPrefix: "/t1/a", Method: "GET"}}},
		&Registration{Service: "a", Routes: []RouteScope{{PathPrefix: "/a", Method: "GET"}}},
	)
	wantGlobal = append(wantGlobal, "/a")
	s := NewStore()
	s.Replace(regs)
	prefixes := func(rs []RouteScope) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.PathPrefix
		}
		return out
	}

	global, tenant := s.RoutesForTenant("t1")
	if !slices.Equal(prefixes(global), wantGlobal) {
		t.Errorf("global order = %v, want %v", prefixes(global), wantGlobal)
	}
	if want := []string{"/t1/a"}; !slices.Equal(prefixes(tenant), want) {
		t.Errorf("tenant order = %v, want %v", prefixes(tenant), want)
	}
	if got := s.AllTenantRoutes(); len(got) != 1 || !slices.Equal(got["t1"], tenant) {
		t.Errorf("AllTenantRoutes = %v, want only t1 with %v", got, tenant)
	}
}
