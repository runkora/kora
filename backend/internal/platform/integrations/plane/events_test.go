package plane

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// workItemUpdated has the shape of a v2 workitem.updated delivery.
const workItemUpdated = `{"version":"v2","delivery_id":"4a0d6e8e-1111-4c4c-9c9c-000000000001",` +
	`"event_id":"9f1c2d3e-2222-4b4b-8a8a-000000000002","entity_id":"5b6c7d8e-3333-4a4a-9b9b-000000000003",` +
	`"entity_type":"issue","event":"workitem.updated","webhook_id":"w-1","workspace_id":"ws-1",` +
	`"data":{"id":"5b6c7d8e-3333-4a4a-9b9b-000000000003","name":"Fix the login","sequence_id":42,` +
	`"project_id":"p-1","state_id":"s-2","created_by_id":"AAAA0000-0000-4000-8000-000000000001",` +
	`"updated_by_id":"BBBB0000-0000-4000-8000-000000000002"},"previous_attributes":{"state_id":"s-1"}}`

// commentCreated has the shape of a v2 workitem.comment.created delivery.
const commentCreated = `{"version":"v2","event_id":"e-2","event":"workitem.comment.created",` +
	`"data":{"id":"wi-1","name":"Fix the login","created_by_id":"cccc0000-0000-4000-8000-000000000003",` +
	`"comment":{"id":"c-1","actor_id":"dddd0000-0000-4000-8000-000000000004","comment_html":"<p>please look</p>"}}}`

func decodeBody(body string) any {
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	dec.UseNumber()
	var doc any
	_ = dec.Decode(&doc)
	return doc
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerify(t *testing.T) {
	a := &planeAdapter{}
	const secret = "plane_wh_0123456789abcdef"
	sig := sign(secret, workItemUpdated)
	tests := []struct {
		name      string
		signature string
		body      string
		wantErr   bool
	}{
		{"valid", sig, workItemUpdated, false},
		{"upper-case hex", strings.ToUpper(sig), workItemUpdated, false},
		{"wrong secret", sign("other", workItemUpdated), workItemUpdated, true},
		{"tampered body", sig, strings.Replace(workItemUpdated, "s-2", "s-3", 1), true},
		{"missing signature", "", workItemUpdated, true},
		{"not hex", "zz" + sig[2:], workItemUpdated, true},
		{"github style prefix", "sha256=" + sig, workItemUpdated, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := a.Verify(secret, http.Header{"X-Plane-Signature": {tt.signature}}, []byte(tt.body))
			if tt.wantErr != (err != nil) || (err != nil && !errors.Is(err, integrations.ErrSignatureInvalid)) {
				t.Errorf("Verify = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

// The delivery id is the body's event_id, so a retry with a new
// X-Plane-Delivery dedupes against the first attempt.
func TestDeliveryIDAndEventType(t *testing.T) {
	a := &planeAdapter{}
	first := http.Header{"X-Plane-Delivery": {"d-1"}, "X-Plane-Event": {"workitem.updated"}}
	retry := http.Header{"X-Plane-Delivery": {"d-2"}, "X-Plane-Event": {"workitem.updated"}}
	if a.DeliveryID(first, []byte(workItemUpdated)) != "9f1c2d3e-2222-4b4b-8a8a-000000000002" ||
		a.DeliveryID(retry, []byte(workItemUpdated)) != a.DeliveryID(first, []byte(workItemUpdated)) {
		t.Errorf("DeliveryID = %q and %q, want the event_id twice", a.DeliveryID(first, []byte(workItemUpdated)), a.DeliveryID(retry, []byte(workItemUpdated)))
	}
	if got := a.DeliveryID(first, []byte(`{"version":"v2"}`)); got != "" {
		t.Errorf("DeliveryID with no event_id = %q, want empty", got)
	}
	if got := a.EventType(first, nil); got != "workitem.updated" {
		t.Errorf("EventType = %q", got)
	}
	if a.Provider() != Provider {
		t.Errorf("Provider = %q", a.Provider())
	}
	if _, ok := any(a).(integrations.IssuedSecret); !ok {
		t.Error("Plane issues the webhook secret")
	}
}

func TestSender(t *testing.T) {
	a := &planeAdapter{}
	tests := []struct {
		name      string
		eventType string
		body      string
		want      string // "" for no sender
	}{
		{"update names the editor", "workitem.updated", workItemUpdated, "bbbb0000-0000-4000-8000-000000000002"},
		{"create names the creator", "workitem.created", workItemUpdated, "aaaa0000-0000-4000-8000-000000000001"},
		{"comment names its author", "workitem.comment.created", commentCreated, "dddd0000-0000-4000-8000-000000000004"},
		// actor_id is the author, and the payload names no editor or deleter.
		{"an updated comment names nobody", "workitem.comment.updated", commentCreated, ""},
		{"a deleted comment names nobody", "workitem.comment.deleted", commentCreated, ""},
		{"an updated comment ignores the work item's editor", "workitem.comment.updated",
			`{"data":{"updated_by_id":"eeee0000-0000-4000-8000-000000000005","comment":{"actor_id":"x"}}}`, ""},
		{"delete names nobody", "workitem.deleted", workItemUpdated, ""},
		{"the string None", "workitem.updated", `{"data":{"updated_by_id":"None"}}`, ""},
		{"an empty id", "workitem.created", `{"data":{"created_by_id":""}}`, ""},
		{"a comment with no author", "workitem.comment.created", `{"data":{"created_by_id":"x","comment":{}}}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ok := a.Sender(tt.eventType, decodeBody(tt.body))
			if ok != (tt.want != "") || s.ID != tt.want || s.ExternalID != tt.want || s.Name != "" || len(s.Roles) != 0 {
				t.Errorf("Sender = %+v, %v, want %q", s, ok, tt.want)
			}
		})
	}
	if got := a.Roles(); got == nil || len(got) != 0 {
		t.Errorf("Roles = %#v, want an empty list", got)
	}
}

// The schema declares the fields triggers on Plane match and template on.
func TestSchema(t *testing.T) {
	var doc struct {
		Events      map[string]json.RawMessage `json:"events"`
		Definitions map[string]json.RawMessage `json:"definitions"`
	}
	if err := json.Unmarshal((&planeAdapter{}).Schema(), &doc); err != nil {
		t.Fatalf("schema: %v", err)
	}
	for _, event := range []string{"workitem.created", "workitem.updated", "workitem.comment.created", "cycle.updated", "module.updated", "page.updated"} {
		if _, ok := doc.Events[event]; !ok {
			t.Errorf("schema has no event %q", event)
		}
	}
	for _, field := range []string{`"state_id"`, `"sequence_id"`, `"project_id"`, `"comment_html"`, `"actor_id"`, `"updated_by_id"`} {
		if !bytes.Contains((&planeAdapter{}).Schema(), []byte(field)) {
			t.Errorf("schema has no field %s", field)
		}
	}
}
