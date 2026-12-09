package routes

import (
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
// replica loads the table in one order and must compile the same bytes.
func TestStore_KeepsTableOrder(t *testing.T) {
	s := NewStore()
	var regs []*Registration
	for _, svc := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		regs = append(regs,
			&Registration{Service: svc, Routes: []RouteScope{{PathPrefix: "/" + svc, Method: "GET"}}},
			&Registration{Service: svc, TenantID: "t1", Routes: []RouteScope{{PathPrefix: "/t1/" + svc, Method: "GET"}}},
		)
	}
	s.Replace(regs)

	var wantGlobal, wantTenant []string
	for _, svc := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		wantGlobal = append(wantGlobal, "/"+svc)
		wantTenant = append(wantTenant, "/t1/"+svc)
	}
	prefixes := func(rs []RouteScope) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.PathPrefix
		}
		return out
	}
	for range 20 {
		global, tenant := s.RoutesForTenant("t1")
		if !slices.Equal(prefixes(global), wantGlobal) || !slices.Equal(prefixes(s.GlobalRoutes()), wantGlobal) {
			t.Fatalf("global order = %v, want %v", prefixes(global), wantGlobal)
		}
		if !slices.Equal(prefixes(tenant), wantTenant) || !slices.Equal(prefixes(s.AllTenantRoutes()["t1"]), wantTenant) {
			t.Fatalf("tenant order = %v, want %v", prefixes(tenant), wantTenant)
		}
	}
	if got := s.RouteTenantIDs(); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("RouteTenantIDs = %v, want [t1]", got)
	}
}
