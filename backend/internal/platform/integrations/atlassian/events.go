package atlassian

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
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
	// accountTypeApp marks an app's account, such as Automation for Jira or
	// a service account.
	accountTypeApp = "app"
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

// siteURL reports whether u is on the site's host, or under the site's Jira
// path on api.atlassian.com, the form REST answers through that host carry.
func (a *atlassianAdapter) siteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Hostname(), a.site) {
		return true
	}
	return u.Hostname() == apiHost && strings.HasPrefix(u.EscapedPath(), "/ex/jira/"+a.cloudID+"/")
}

// DeliveryID is X-Atlassian-Webhook-Identifier. Jira keeps it across retries.
func (a *atlassianAdapter) DeliveryID(headers http.Header, _ []byte) string {
	return headers.Get("X-Atlassian-Webhook-Identifier")
}

// actorPath is the path of the account that caused the event: the comment's
// last editor, else its author, on a comment create or update, nobody on a
// comment delete, and user otherwise.
func actorPath(event string, doc any) string {
	switch event {
	case "comment_created", "comment_updated":
		if integrations.ResolvePath(doc, "comment.updateAuthor.accountId") != "" {
			return "comment.updateAuthor"
		}
		return "comment.author"
	case "comment_deleted":
		return ""
	}
	return "user"
}

// EventType is the body's webhookEvent, such as jira:issue_updated. A
// delivery an app caused has none and matches no trigger. An agent's own
// changes through the service account then start no run.
func (a *atlassianAdapter) EventType(_ http.Header, body []byte) string {
	var doc any
	_ = json.Unmarshal(body, &doc)
	event := integrations.ResolvePath(doc, "webhookEvent")
	if path := actorPath(event, doc); path != "" && integrations.ResolvePath(doc, path+".accountType") == accountTypeApp {
		return ""
	}
	return event
}

//go:embed schemas/atlassian.json
var atlassianSchema []byte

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
