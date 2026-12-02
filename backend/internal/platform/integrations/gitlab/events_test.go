package gitlab

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// Payloads in the shape GitLab CE 19.6 sends, cut to the fields the adapter reads.
const (
	issuePayload = `{"object_kind":"issue","event_type":"issue","user":{"id":1,"username":"Root","name":"Administrator"},` +
		`"project":{"id":1,"path_with_namespace":"example-org/platform"},` +
		`"object_attributes":{"iid":1,"action":"open","url":"https://gitlab.example.org/example-org/platform/-/work_items/1"}}`
	mrNotePayload = `{"object_kind":"note","event_type":"note","user":{"id":1,"username":"root"},` +
		`"project":{"path_with_namespace":"example-org/platform"},` +
		`"object_attributes":{"note":"mr comment","noteable_type":"MergeRequest","url":"https://gitlab.example.org/example-org/platform/-/merge_requests/1#note_2"},` +
		`"merge_request":{"iid":1,"url":"https://gitlab.example.org/example-org/platform/-/merge_requests/1"}}`
	pushPayload = `{"object_kind":"push","event_name":"push","user_id":1,"user_username":"root","ref":"refs/heads/main",` +
		`"project":{"path_with_namespace":"example-org/platform"}}`
	confidentialNotePayload = `{"object_kind":"note","event_type":"confidential_note","user":{"id":1,"username":"root"},` +
		`"project":{"path_with_namespace":"example-org/platform"}}`
)

func sourceAdapter(t *testing.T, verification string, now time.Time) *gitlabAdapter {
	t.Helper()
	a, err := (&gitlabAdapter{now: func() time.Time { return now }}).ForSource(map[string]any{"group": "example-org", "verification": verification})
	if err != nil {
		t.Fatalf("ForSource: %v", err)
	}
	return a.(*gitlabAdapter)
}

func sign(key []byte, id string, ts time.Time, body string) http.Header {
	stamp := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "." + body))
	h := http.Header{}
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", stamp)
	h.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return h
}

func TestVerify_Signing(t *testing.T) {
	now := time.Unix(1796223182, 0)
	key := []byte("0123456789abcdef0123456789abcdef")
	secret := integrations.StandardWebhooksSecretPrefix + base64.StdEncoding.EncodeToString(key)
	a := sourceAdapter(t, VerificationSigning, now)

	if err := a.Verify(secret, sign(key, "d-1", now, issuePayload), []byte(issuePayload)); err != nil {
		t.Errorf("Verify(signed) = %v", err)
	}
	if err := a.Verify(secret, sign([]byte("another key of thirty-two bytes!"), "d-1", now, issuePayload), []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("Verify(other key) = %v", err)
	}
	if err := a.Verify(secret, sign(key, "d-1", now.Add(-10*time.Minute), issuePayload), []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("Verify(stale) = %v", err)
	}
	// A token header does not pass a signing source.
	h := http.Header{}
	h.Set("X-Gitlab-Token", secret)
	if err := a.Verify(secret, h, []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("Verify(token on a signing source) = %v", err)
	}
}

func TestVerify_Token(t *testing.T) {
	a := sourceAdapter(t, VerificationToken, time.Now())
	h := http.Header{}
	h.Set("X-Gitlab-Token", "shared-secret")
	if err := a.Verify("shared-secret", h, []byte(issuePayload)); err != nil {
		t.Errorf("Verify(token) = %v", err)
	}
	if err := a.Verify("other", h, []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("Verify(wrong token) = %v", err)
	}
	if err := a.Verify("shared-secret", http.Header{}, []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("Verify(no token) = %v", err)
	}
}

// An authentic delivery from a project outside the group is refused.
func TestVerify_OutsideGroup(t *testing.T) {
	a := sourceAdapter(t, VerificationToken, time.Now())
	h := http.Header{}
	h.Set("X-Gitlab-Token", "s")
	for _, body := range []string{
		`{"object_kind":"issue","project":{"path_with_namespace":"other-org/outside"}}`,
		`{"object_kind":"issue","project":{"path_with_namespace":"example-orgx/platform"}}`,
		`{"event_name":"user_add_to_group","group_path":"other-org"}`,
		`{"event_name":"subgroup_create","full_path":"example-orgx/team"}`,
		`not json`,
	} {
		if err := a.Verify("s", h, []byte(body)); !errors.Is(err, integrations.ErrOutsideAccount) {
			t.Errorf("Verify(%s) = %v, want ErrOutsideAccount", body, err)
		}
	}
	// A subgroup's project, a path in another case, the group's own group-level
	// events and a group-level event that names no path are inside.
	for _, body := range []string{
		`{"project":{"path_with_namespace":"Example-Org/team/api"}}`,
		`{"event_name":"user_add_to_group","group_path":"example-org","user_id":1}`,
		`{"event_name":"subgroup_create","full_path":"example-org/team"}`,
		`{"event_name":"project_create","path_with_namespace":"example-org/new"}`,
		`{"event_name":"member_access_granted"}`,
	} {
		if err := a.Verify("s", h, []byte(body)); err != nil {
			t.Errorf("Verify(%s) = %v, want inside", body, err)
		}
	}
}

func TestForSource_Refuses(t *testing.T) {
	for _, cfg := range []map[string]any{
		{}, {"group": "example-org"}, {"group": "example-org", "verification": "hmac"}, {"group": "a b", "verification": "token"},
	} {
		if _, err := (&gitlabAdapter{}).ForSource(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("ForSource(%v) = %v", cfg, err)
		}
	}
	// The registered adapter has no config and refuses every delivery.
	if err := (&gitlabAdapter{}).Verify("s", http.Header{"X-Gitlab-Token": {"s"}}, []byte(issuePayload)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("registered Verify = %v", err)
	}
}

func TestDeliveryIDAndEventType(t *testing.T) {
	a := &gitlabAdapter{}
	h := http.Header{}
	h.Set("Idempotency-Key", "idem-1")
	if got := a.DeliveryID(h, nil); got != "idem-1" {
		t.Errorf("DeliveryID(Idempotency-Key) = %q", got)
	}
	h.Set("webhook-id", "wh-1")
	if got := a.DeliveryID(h, nil); got != "wh-1" {
		t.Errorf("DeliveryID(webhook-id) = %q", got)
	}
	for body, want := range map[string]string{
		issuePayload: "issue", mrNotePayload: "note", pushPayload: "push", confidentialNotePayload: "confidential_note",
		`{"object_kind":"issue","event_type":"confidential_issue"}`: "confidential_issue",
		`{"event_name":"user_add_to_group","group_path":"example-org"}`: "user_add_to_group",
	} {
		if got := a.EventType(nil, []byte(body)); got != want {
			t.Errorf("EventType = %q, want %q", got, want)
		}
	}
}

func decode(t *testing.T, body string) any {
	t.Helper()
	var doc any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSender(t *testing.T) {
	a := &gitlabAdapter{}
	if s, ok := a.Sender("issue", decode(t, issuePayload)); !ok || s.ID != "root" || s.ExternalID != "1" || s.Name != "Root" || len(s.Roles) != 0 {
		t.Errorf("Sender(issue) = %+v, %v", s, ok)
	}
	if s, ok := a.Sender("push", decode(t, pushPayload)); !ok || s.ExternalID != "1" || s.ID != "root" {
		t.Errorf("Sender(push) = %+v, %v", s, ok)
	}
	if _, ok := a.Sender("release", decode(t, `{"object_kind":"release"}`)); ok {
		t.Error("Sender(release) found a sender")
	}
}
