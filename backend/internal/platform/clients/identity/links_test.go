package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestResolveIntegrationSender(t *testing.T) {
	status, answer := http.StatusOK, `{"user_id":"usr_42b7e9c1","display_name":"Dana Lee","method":"link","roles":["platform-admin"]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/identity/internal/integration-links/resolve" || r.Header.Get("Authorization") != "Bearer system-token" {
			t.Errorf("request = %s %s, Authorization %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["tenant_id"] != "example" || body["integration"] != "github-example-org" || body["external_user_id"] != "583231" {
			t.Errorf("body = %v", body)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewClient(server.URL, logging.NewLogger())
	resolve := func() (ResolvedSender, error) {
		return client.ResolveIntegrationSender(context.Background(), "system-token", "example", "github-example-org", "583231")
	}

	want := ResolvedSender{UserID: "usr_42b7e9c1", DisplayName: "Dana Lee", Method: SenderMatchLink, Roles: []string{"platform-admin"}}
	if got, err := resolve(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ResolveIntegrationSender = %+v, %v", got, err)
	}
	status = http.StatusForbidden
	if _, err := resolve(); !errors.Is(err, ErrUnexpectedStatus) {
		t.Errorf("a refused caller = %v, want ErrUnexpectedStatus", err)
	}
}

func TestResolveObjectKey(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/api/v1/identity/internal/integration-links/object-key" || r.Header.Get("Authorization") != "Bearer system-token" ||
			body["tenant_id"] != "example" || body["integration"] != "plane-example" || body["object"] != "p-1" {
			t.Errorf("request = %s %v, Authorization %q", r.URL.Path, body, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"key":"FAC"}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, logging.NewLogger())
	if key, err := client.ResolveObjectKey(context.Background(), "system-token", "example", "plane-example", "p-1"); err != nil || key != "FAC" {
		t.Errorf("ResolveObjectKey = %q, %v", key, err)
	}
	status = http.StatusBadGateway
	if _, err := client.ResolveObjectKey(context.Background(), "system-token", "example", "plane-example", "p-1"); !errors.Is(err, ErrUnexpectedStatus) {
		t.Errorf("a failed lookup = %v, want ErrUnexpectedStatus", err)
	}
}

func TestSweepIntegrationLinks(t *testing.T) {
	var got struct {
		TenantID     string           `json:"tenant_id"`
		Integrations []IntegrationRef `json:"integrations"`
	}
	var raw map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/identity/internal/integration-links/sweep" || r.Header.Get("Authorization") != "Bearer system-token" {
			t.Errorf("request = %s, Authorization %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		body := json.NewDecoder(r.Body)
		if err := body.Decode(&raw); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(raw["tenant_id"], &got.TenantID)
		_ = json.Unmarshal(raw["integrations"], &got.Integrations)
		_, _ = w.Write([]byte(`{"removed":1}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, logging.NewLogger())

	keep := []IntegrationRef{{Name: "github-example-org", UID: "5f0b1d2e"}}
	if err := client.SweepIntegrationLinks(context.Background(), "system-token", "example", keep); err != nil {
		t.Fatalf("SweepIntegrationLinks: %v", err)
	}
	if got.TenantID != "example" || len(got.Integrations) != 1 || got.Integrations[0] != keep[0] {
		t.Errorf("body = %+v", got)
	}
	// A tenant with no integrations sends an empty list, never null.
	if err := client.SweepIntegrationLinks(context.Background(), "system-token", "example", nil); err != nil {
		t.Fatalf("SweepIntegrationLinks: %v", err)
	}
	if string(raw["integrations"]) != "[]" {
		t.Errorf("integrations = %s, want []", raw["integrations"])
	}
}
