package atlassian

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

const (
	// siteKey and cloudIDKey are the source config keys the Atlassian
	// definition projects.
	siteKey    = "site"
	cloudIDKey = "cloudId"
	// signaturePrefix is the only X-Hub-Signature method the adapter checks.
	signaturePrefix = "sha256="
	// accountTypePerson is the accountType of a person's Atlassian account.
	// An app, such as a service account, and a service desk customer have others.
	accountTypePerson = "atlassian"
)

// ErrInvalidConfig is returned for a source config without a site and its cloudId.
var ErrInvalidConfig = errors.New("an atlassian source config needs site, the site's host, and cloudId")

// atlassianAdapter receives the Jira admin webhooks of one Atlassian site.
type atlassianAdapter struct {
	// site is the site's host. It is "" for the registered adapter, which
	// refuses every delivery.
	site    string
	cloudID string
}

func (a *atlassianAdapter) Provider() string { return Provider }

// ValidateConfig accepts the config the Atlassian definition projects.
func (a *atlassianAdapter) ValidateConfig(config map[string]any) error {
	_, err := a.ForSource(config)
	return err
}

// ForSource returns the adapter for a source whose config names its site.
func (a *atlassianAdapter) ForSource(config map[string]any) (integrations.EventAdapter, error) {
	site, _ := config[siteKey].(string)
	cloudID, _ := config[cloudIDKey].(string)
	if !sitePattern.MatchString(site) || !cloudIDPattern.MatchString(cloudID) {
		return nil, ErrInvalidConfig
	}
	return &atlassianAdapter{site: site, cloudID: cloudID}, nil
}

// Verify checks the sha256 HMAC of the raw body in X-Hub-Signature, then
// refuses a delivery from another site with ErrOutsideAccount.
func (a *atlassianAdapter) Verify(secret string, headers http.Header, body []byte) error {
	sig, ok := strings.CutPrefix(headers.Get("X-Hub-Signature"), signaturePrefix)
	if a.site == "" || !ok {
		return integrations.ErrSignatureInvalid
	}
	if err := integrations.VerifyHexHMACSHA256(secret, sig, body); err != nil {
		return err
	}
	if !a.fromSite(body) {
		return integrations.ErrOutsideAccount
	}
	return nil
}

// fromSite reports whether every top-level object's self URL names the site,
// and at least one does.
func (a *atlassianAdapter) fromSite(body []byte) bool {
	var objects map[string]json.RawMessage
	if json.Unmarshal(body, &objects) != nil {
		return false
	}
	seen := false
	for _, raw := range objects {
		var obj struct {
			Self string `json:"self"`
		}
		if json.Unmarshal(raw, &obj) != nil || obj.Self == "" {
			continue
		}
		if !a.siteURL(obj.Self) {
			return false
		}
		seen = true
	}
	return seen
}

// siteURL reports whether raw is an https URL on the site's host, or under
// the site's Jira path on api.atlassian.com, the form REST answers through
// that host carry. A path with a dot segment, a double slash or an escape
// does not pass.
func (a *atlassianAdapter) siteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	p := u.EscapedPath()
	if !canonicalPath(p) {
		return false
	}
	if u.Hostname() == a.site {
		return true
	}
	return u.Hostname() == apiHost && strings.HasPrefix(p, "/ex/jira/"+a.cloudID+"/")
}

// canonicalPath reports whether p is empty or an absolute path that cleans to
// itself, with no escape.
func canonicalPath(p string) bool {
	if p == "" {
		return true
	}
	return !strings.Contains(p, "%") && path.Clean(p) == strings.TrimSuffix(p, "/")
}

// DeliveryID is X-Atlassian-Webhook-Identifier. Jira keeps it across retries.
func (a *atlassianAdapter) DeliveryID(headers http.Header, _ []byte) string {
	return headers.Get("X-Atlassian-Webhook-Identifier")
}

// actorPath is the path of the account that caused the event: the comment's
// last editor when the payload has one, else its author, on a comment create
// or update, and user on an issue event. Other events, such as a comment
// delete, name no actor.
func actorPath(event string, doc any) string {
	switch {
	case event == "comment_created" || event == "comment_updated":
		if integrations.ResolveNode(doc, "comment.updateAuthor") != nil {
			return "comment.updateAuthor"
		}
		return "comment.author"
	case strings.HasPrefix(event, "jira:issue_"):
		return "user"
	}
	return ""
}

// EventType is the body's webhookEvent, such as jira:issue_updated, for an
// event the schema covers. Any other event, and an event whose actor is not a
// person with an account id, has none and matches no trigger. An agent's own
// changes through the service account, an app, then start no run.
func (a *atlassianAdapter) EventType(_ http.Header, body []byte) string {
	var doc any
	_ = json.Unmarshal(body, &doc)
	event := integrations.ResolvePath(doc, "webhookEvent")
	if !schemaEvents[event] {
		return ""
	}
	path := actorPath(event, doc)
	if path != "" && (integrations.ResolvePath(doc, path+".accountId") == "" || integrations.ResolvePath(doc, path+".accountType") != accountTypePerson) {
		return ""
	}
	return event
}

//go:embed schemas/atlassian.json
var atlassianSchema []byte

// schemaEvents are the event types the schema covers.
var schemaEvents = func() map[string]bool {
	var schema struct {
		Events map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(atlassianSchema, &schema); err != nil {
		panic("atlassian schema: " + err.Error())
	}
	events := make(map[string]bool, len(schema.Events))
	for e := range schema.Events {
		events[e] = true
	}
	return events
}()

// Schema is a hand-written schema of the Jira issue and comment payloads.
func (a *atlassianAdapter) Schema() []byte { return atlassianSchema }

func (a *atlassianAdapter) ProviderIssuesSecret() {}

// Sender reads the actor's accountId, the link key, and display name. A
// payload names no role.
func (a *atlassianAdapter) Sender(eventType string, body any) (integrations.Sender, bool) {
	path := actorPath(eventType, body)
	if path == "" {
		return integrations.Sender{}, false
	}
	id := integrations.ResolvePath(body, path+".accountId")
	if id == "" {
		return integrations.Sender{}, false
	}
	return integrations.Sender{ID: id, ExternalID: id, Name: integrations.ResolvePath(body, path+".displayName")}, true
}

// NormalizeID trims an accountId. Atlassian account ids are case sensitive.
func (a *atlassianAdapter) NormalizeID(id string) string { return strings.TrimSpace(id) }

// Roles is empty: a Jira payload reports no role for its actor.
func (a *atlassianAdapter) Roles() []integrations.SenderRole { return []integrations.SenderRole{} }
