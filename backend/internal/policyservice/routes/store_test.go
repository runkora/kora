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
	s.Replace([]*Registration{
		{Service: "b", Routes: []RouteScope{{PathPrefix: "/b", Method: "GET"}}},
		{Service: "a", TenantID: "t1", Routes: []RouteScope{{PathPrefix: "/t1/a", Method: "GET"}}},
		{Service: "a", Routes: []RouteScope{{PathPrefix: "/a", Method: "GET"}}},
	})
	prefixes := func(rs []RouteScope) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.PathPrefix
		}
		return out
	}

	global, tenant := s.RoutesForTenant("t1")
	if want := []string{"/b", "/a"}; !slices.Equal(prefixes(global), want) {
		t.Errorf("global order = %v, want %v", prefixes(global), want)
	}
	if want := []string{"/t1/a"}; !slices.Equal(prefixes(tenant), want) {
		t.Errorf("tenant order = %v, want %v", prefixes(tenant), want)
	}
	if got := s.RouteTenantIDs(); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("RouteTenantIDs = %v, want [t1]", got)
	}
}
