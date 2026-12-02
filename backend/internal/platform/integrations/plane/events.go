package plane

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// planeAdapter receives a Plane workspace webhook in the v2 payload format.
type planeAdapter struct {
	// workspaceURL is the workspace's web URL from the source's config, or ""
	// for the registered adapter, which links nothing.
	workspaceURL string
}

func (a *planeAdapter) Provider() string { return Provider }

// Verify checks X-Plane-Signature, the hex HMAC-SHA256 of the raw body keyed
// by the webhook secret, in constant time. Plane signs no timestamp, so replay
// protection rests on DeliveryID.
func (a *planeAdapter) Verify(secret string, headers http.Header, body []byte) error {
	want, err := hex.DecodeString(headers.Get("X-Plane-Signature"))
	if err != nil || len(want) == 0 {
		return integrations.ErrSignatureInvalid
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal(want, mac.Sum(nil)) {
		return integrations.ErrSignatureInvalid
	}
	return nil
}

// DeliveryID returns the body's event_id. Plane keeps it across the retries of
// one event, while X-Plane-Delivery changes on each attempt. A body with no
// event_id is refused by ingest.
func (a *planeAdapter) DeliveryID(_ http.Header, body []byte) string {
	var envelope struct {
		EventID string `json:"event_id"`
	}
	_ = json.Unmarshal(body, &envelope)
	return envelope.EventID
}

// EventType is X-Plane-Event, such as workitem.updated.
func (a *planeAdapter) EventType(headers http.Header, _ []byte) string {
	return headers.Get("X-Plane-Event")
}

//go:embed schemas/plane.json
var planeSchema []byte

// Schema is a hand-written schema of the v2 payloads. Plane publishes none.
func (a *planeAdapter) Schema() []byte { return planeSchema }

func (a *planeAdapter) ProviderIssuesSecret() {}

// Sender reads the Plane user id of the person who caused the event: the
// author of a new comment, the creator on a create and the last editor on an
// update. A comment's actor_id is its author, and a comment payload names no
// editor, so a comment update or delete has no sender. Plane writes "None" for
// a field with no user. The payload carries no name.
func (a *planeAdapter) Sender(eventType string, body any) (integrations.Sender, bool) {
	var path string
	switch {
	case eventType == "workitem.comment.created":
		path = "data.comment.actor_id"
	case strings.Contains(eventType, ".comment."):
		return integrations.Sender{}, false
	case strings.HasSuffix(eventType, ".created"):
		path = "data.created_by_id"
	case strings.HasSuffix(eventType, ".updated"):
		path = "data.updated_by_id"
	default:
		return integrations.Sender{}, false
	}
	id := a.NormalizeID(integrations.ResolvePath(body, path))
	if id == "" || id == "none" {
		return integrations.Sender{}, false
	}
	return integrations.Sender{ID: id, ExternalID: id}, true
}

// NormalizeID lowercases a user id. Plane user ids are UUIDs.
func (a *planeAdapter) NormalizeID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// Roles is empty: a Plane payload reports no role for its sender.
func (a *planeAdapter) Roles() []integrations.SenderRole { return []integrations.SenderRole{} }
