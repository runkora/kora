package identity

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

const registryJSON = `[
  {"tenant_id":"t1","namespace":"kora-tenant-t1","name":"slack-engineering","uid":"uid-sl","provider":"slack","display_name":"Engineering",
   "account_linking":{"client_id":"401.501","email_matching":true,"external_account":"T1",
     "authorize_url":"https://slack.com/openid/connect/authorize","token_url":"https://slack.com/api/openid.connect.token","api_url":"https://slack.com/api"}},
  {"tenant_id":"t1","namespace":"kora-tenant-t1","name":"github-example-org","uid":"uid-gh","provider":"github","display_name":"example-org","account_linking":null},
  {"tenant_id":"t2","namespace":"kora-tenant-t2","name":"slack-engineering","uid":"uid-other","provider":"slack","account_linking":{"client_id":"x"}}
]`

func TestIntegrationRegistry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "integrations.json")
	secrets := filepath.Join(dir, "secrets")
	if err := os.Mkdir(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := NewIntegrationRegistry(path, secrets, logging.NewLoggerWithOutput(io.Discard))

	// A registry the operator has not written yet lists nothing.
	if _, ok := r.Get("t1", "slack-engineering"); ok || len(r.Linkable("t1")) != 0 {
		t.Fatal("an absent registry lists an integration")
	}

	write(path, registryJSON)
	in, ok := r.Get("t1", "slack-engineering")
	if !ok || in.UID != "uid-sl" || in.AccountLinking == nil || !in.AccountLinking.EmailMatching || in.AccountLinking.ExternalAccount != "T1" {
		t.Fatalf("Get = %+v, %v", in, ok)
	}
	if ref := in.ref(); ref != (IntegrationRef{Name: "slack-engineering", UID: "uid-sl", EmailMatching: true}) {
		t.Errorf("ref = %+v", ref)
	}
	// One tenant never reads another's integration of the same name.
	if other, _ := r.Get("t2", "slack-engineering"); other.UID != "uid-other" {
		t.Errorf("t2's integration = %+v", other)
	}
	if _, ok := r.Get("t3", "slack-engineering"); ok {
		t.Error("a tenant with no integrations found one")
	}
	if got := r.Linkable("t1"); len(got) != 1 || got[0].Name != "slack-engineering" {
		t.Errorf("Linkable = %+v, want only the integration with account linking", got)
	}

	// Secrets are read at each use under <namespace>.<name>.<kind>.
	if _, err := r.ClientSecret(in); !errors.Is(err, ErrIntegrationSecretMissing) {
		t.Errorf("ClientSecret before the mount = %v, want ErrIntegrationSecretMissing", err)
	}
	write(filepath.Join(secrets, "kora-tenant-t1.slack-engineering.client-secret"), "s3cret\n")
	write(filepath.Join(secrets, "kora-tenant-t1.slack-engineering.bot-token"), "xoxb-1")
	if got, err := r.ClientSecret(in); err != nil || got != "s3cret" {
		t.Errorf("ClientSecret = %q, %v", got, err)
	}
	if got, err := r.BotToken(in); err != nil || got != "xoxb-1" {
		t.Errorf("BotToken = %q, %v", got, err)
	}
	// A name cannot step out of the mount.
	write(filepath.Join(dir, "client-secret"), "outside")
	escape := RegisteredIntegration{Namespace: "..", Name: "/.."}
	if got, err := r.ClientSecret(escape); !errors.Is(err, ErrIntegrationSecretMissing) {
		t.Errorf("ClientSecret outside the mount = %q, %v", got, err)
	}

	// A changed file is read again, and one that fails to parse keeps the last good contents.
	later := time.Now().Add(2 * time.Second)
	write(path, `[{"tenant_id":"t1","name":"slack-engineering","uid":"uid-sl-2","account_linking":{}}]`)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if in, _ := r.Get("t1", "slack-engineering"); in.UID != "uid-sl-2" {
		t.Errorf("after a change UID = %q, want uid-sl-2", in.UID)
	}
	write(path, `not json`)
	if err := os.Chtimes(path, later.Add(time.Second), later.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if in, ok := r.Get("t1", "slack-engineering"); !ok || in.UID != "uid-sl-2" {
		t.Errorf("after a bad write = %+v, %v, want the last good contents", in, ok)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("t1", "slack-engineering"); !ok {
		t.Error("a registry that disappeared dropped its last good contents")
	}
}
