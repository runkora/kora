package atlassian

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

const site = "example-org.atlassian.net"

// Payloads in the shape Jira Cloud admin webhooks send, cut to the fields the adapter reads.
const (
	issueUpdated = `{"webhookEvent":"jira:issue_updated","issue_event_type_name":"issue_generic",` +
		`"user":{"self":"https://example-org.atlassian.net/rest/api/2/user?accountId=712020:aa","accountId":"712020:aa","displayName":"Dana Lee","accountType":"atlassian"},` +
		`"issue":{"id":"10001","self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`
	commentCreated = `{"webhookEvent":"comment_created",` +
		`"comment":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001/comment/10100",` +
		`"author":{"accountId":"712020:aa","displayName":"Dana Lee","accountType":"atlassian"},` +
		`"updateAuthor":{"accountId":"712020:aa","displayName":"Dana Lee","accountType":"atlassian"}},` +
		`"issue":{"id":"10001","self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`
	appComment = `{"webhookEvent":"comment_created",` +
		`"comment":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001/comment/10101",` +
		`"author":{"accountId":"712020:bot","displayName":"kora agent","accountType":"app"}},` +
		`"issue":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`
	otherSite = `{"webhookEvent":"jira:issue_updated","user":{"accountId":"712020:aa","accountType":"atlassian"},` +
		`"issue":{"self":"https://other.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`
	mixedSites = `{"webhookEvent":"jira:issue_updated",` +
		`"user":{"self":"https://other.atlassian.net/rest/api/2/user?accountId=x","accountId":"x","accountType":"atlassian"},` +
		`"issue":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`
	noSelf = `{"webhookEvent":"jira:issue_updated","issue":{"key":"KORA-12"}}`
	// REST answers through api.atlassian.com carry self URLs under the site's cloudId.
	apiHostIssue = `{"webhookEvent":"jira:issue_updated","user":{"accountId":"712020:aa","accountType":"atlassian"},` +
		`"issue":{"self":"https://api.atlassian.com/ex/jira/` + cloudID + `/rest/api/2/issue/10001","key":"KORA-12"}}`
	otherCloudIssue = `{"webhookEvent":"jira:issue_updated","user":{"accountId":"712020:aa","accountType":"atlassian"},` +
		`"issue":{"self":"https://api.atlassian.com/ex/jira/11111111-2222-3333-4444-555555555555/rest/api/2/issue/1","key":"KORA-12"}}`
)

func sourceAdapter(t *testing.T) *atlassianAdapter {
	t.Helper()
	a, err := (&atlassianAdapter{}).ForSource(map[string]any{"site": site, "cloudId": cloudID})
	if err != nil {
		t.Fatal(err)
	}
	return a.(*atlassianAdapter)
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerify(t *testing.T) {
	const secret = "It's a Secret to Everybody"
	a := sourceAdapter(t)
	header := func(v string) http.Header {
		h := http.Header{}
		if v != "" {
			h.Set("X-Hub-Signature", v)
		}
		return h
	}
	// The test vector from Atlassian's webhook documentation.
	if got := sign(secret, "Hello World!"); got != "a4771c39fbe90f317c7824e83ddef3caae9cb3d976c214ace1f2937e133263c9" {
		t.Fatalf("sign = %s", got)
	}
	tests := []struct {
		name, body, signature string
		want                  error
	}{
		{"signed issue event", issueUpdated, "sha256=" + sign(secret, issueUpdated), nil},
		{"signed comment event", commentCreated, "sha256=" + sign(secret, commentCreated), nil},
		{"missing signature", issueUpdated, "", integrations.ErrSignatureInvalid},
		{"wrong secret", issueUpdated, "sha256=" + sign("other", issueUpdated), integrations.ErrSignatureInvalid},
		{"another method", issueUpdated, "sha1=" + sign(secret, issueUpdated), integrations.ErrSignatureInvalid},
		{"no method", issueUpdated, sign(secret, issueUpdated), integrations.ErrSignatureInvalid},
		{"another site", otherSite, "sha256=" + sign(secret, otherSite), integrations.ErrOutsideAccount},
		{"one object from another site", mixedSites, "sha256=" + sign(secret, mixedSites), integrations.ErrOutsideAccount},
		{"no self url", noSelf, "sha256=" + sign(secret, noSelf), integrations.ErrOutsideAccount},
		{"self under the site's cloudId", apiHostIssue, "sha256=" + sign(secret, apiHostIssue), nil},
		{"self under another cloudId", otherCloudIssue, "sha256=" + sign(secret, otherCloudIssue), integrations.ErrOutsideAccount},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := a.Verify(secret, header(tc.signature), []byte(tc.body)); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Errorf("Verify = %v, want %v", err, tc.want)
			}
		})
	}
	unconfigured := &atlassianAdapter{}
	if err := unconfigured.Verify(secret, header("sha256="+sign(secret, issueUpdated)), []byte(issueUpdated)); !errors.Is(err, integrations.ErrSignatureInvalid) {
		t.Errorf("registered adapter Verify = %v", err)
	}
}

func TestForSource(t *testing.T) {
	for _, config := range []map[string]any{{}, {"site": "https://example-org.atlassian.net", "cloudId": cloudID}, {"site": 7, "cloudId": cloudID}, {"site": site}} {
		if _, err := (&atlassianAdapter{}).ForSource(config); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("ForSource(%v) = %v", config, err)
		}
	}
}

func TestDeliveryIDAndEventType(t *testing.T) {
	a := sourceAdapter(t)
	h := http.Header{}
	h.Set("X-Atlassian-Webhook-Identifier", "d-1")
	if got := a.DeliveryID(h, nil); got != "d-1" {
		t.Errorf("DeliveryID = %q", got)
	}
	for body, want := range map[string]string{
		issueUpdated:   "jira:issue_updated",
		commentCreated: "comment_created",
		appComment:     "",
		`{"webhookEvent":"comment_deleted","comment":{"author":{"accountType":"app"}}}`: "comment_deleted",
		`{"webhookEvent":"jira:issue_created","user":{"accountType":"app"}}`:            "",
		// An actor that names no account, or is not a person, starts nothing.
		`{"webhookEvent":"jira:issue_updated","issue":{"key":"KORA-12"}}`:                                                                                                           "",
		`{"webhookEvent":"comment_created","comment":{"body":"x"}}`:                                                                                                                 "",
		`{"webhookEvent":"jira:issue_updated","user":{"accountId":"712020:aa"}}`:                                                                                                    "",
		`{"webhookEvent":"jira:issue_updated","user":{"accountId":"qm:1","accountType":"customer"}}`:                                                                                "",
		`{"webhookEvent":"comment_updated","comment":{"author":{"accountId":"712020:aa","accountType":"atlassian"},"updateAuthor":{"accountId":"712020:bot","accountType":"app"}}}`: "",
		// An editor without an account id does not fall back to the author.
		`{"webhookEvent":"comment_updated","comment":{"author":{"accountId":"712020:aa","accountType":"atlassian"},"updateAuthor":{"accountType":"app"}}}`: "",
		// A null editor leaves the author as the actor, and a person editing an app's comment counts.
		`{"webhookEvent":"comment_updated","comment":{"author":{"accountId":"712020:aa","accountType":"atlassian"},"updateAuthor":null}}`:                                           "comment_updated",
		`{"webhookEvent":"comment_updated","comment":{"author":{"accountId":"712020:bot","accountType":"app"},"updateAuthor":{"accountId":"712020:aa","accountType":"atlassian"}}}`: "comment_updated",
		// Events outside the schema start nothing, whoever caused them.
		`{"webhookEvent":"worklog_created","worklog":{"author":{"accountId":"712020:bot","accountType":"app"}}}`: "",
		`{"webhookEvent":"user_updated","user":{"accountId":"712020:aa","accountType":"atlassian"}}`:             "",
	} {
		if got := a.EventType(nil, []byte(body)); got != want {
			t.Errorf("EventType(%s) = %q, want %q", body, got, want)
		}
	}
}

func TestSender(t *testing.T) {
	a := sourceAdapter(t)
	decode := func(s string) any {
		var doc any
		if err := json.Unmarshal([]byte(s), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	dana := integrations.Sender{ID: "712020:aa", ExternalID: "712020:aa", Name: "Dana Lee"}
	if got, ok := a.Sender("jira:issue_updated", decode(issueUpdated)); !ok || got.ID != dana.ID || got.ExternalID != dana.ExternalID || got.Name != dana.Name {
		t.Errorf("issue sender = %+v, %v", got, ok)
	}
	if got, ok := a.Sender("comment_created", decode(commentCreated)); !ok || got.ExternalID != dana.ExternalID {
		t.Errorf("comment sender = %+v, %v", got, ok)
	}
	edited := `{"comment":{"author":{"accountId":"a"},"updateAuthor":{"accountId":"b","displayName":"Editor"}}}`
	if got, ok := a.Sender("comment_updated", decode(edited)); !ok || got.ExternalID != "b" || got.Name != "Editor" {
		t.Errorf("edited comment sender = %+v, %v", got, ok)
	}
	if got, ok := a.Sender("comment_deleted", decode(commentCreated)); ok {
		t.Errorf("deleted comment sender = %+v", got)
	}
	// A user event's user is the account that changed, not the actor.
	if got, ok := a.Sender("user_updated", decode(issueUpdated)); ok {
		t.Errorf("user event sender = %+v", got)
	}
}

func TestSiteURL(t *testing.T) {
	a := sourceAdapter(t)
	for raw, want := range map[string]bool{
		"https://example-org.atlassian.net/rest/api/2/issue/1":                              true,
		"https://EXAMPLE-ORG.atlassian.net/rest/api/2/issue/1":                              false,
		"https://example-orK.atlassian.net/rest":                                            false,
		"https://api.atlassian.com/ex/jira/" + cloudID + "/rest/api/2/issue/1":              true,
		"https://api.atlassian.com/ex/jira/" + cloudID + "/../other/rest/api/2/issue/1":     false,
		"https://api.atlassian.com/ex/jira/" + cloudID + "/%2e%2e/other/rest/api/2/issue/1": false,
		"https://api.atlassian.com/ex/jira/" + cloudID + "//rest":                           false,
		"https://api.atlassian.com/ex/confluence/" + cloudID + "/wiki":                      false,
		"http://example-org.atlassian.net/rest/api/2/issue/1":                               false,
		"https://example-org.atlassian.net:8443/rest/api/2/issue/1":                         false,
		"https://example-org.atlassian.net@evil.example.org/rest":                           false,
		"https://evil.example.org/rest?site=example-org.atlassian.net":                      false,
		"https://example-org.atlassian.net/rest/api/2/user?accountId=712020:aa":             true,
	} {
		if got := a.siteURL(raw); got != want {
			t.Errorf("siteURL(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestObjects(t *testing.T) {
	a := sourceAdapter(t)
	var doc any
	_ = json.Unmarshal([]byte(commentCreated), &doc)
	links := a.Objects("comment_created", doc)
	if len(links) != 1 || links[0].URL != "https://example-org.atlassian.net/browse/KORA-12" || links[0].Label != "KORA-12" || links[0].Provider != Provider {
		t.Fatalf("Objects = %+v", links)
	}
	if obj := links[0].Object; obj == nil || obj.Key() != "atlassian:example-org.atlassian.net/KORA-12" || obj.Ref != "KORA-12" || !obj.Linkable {
		t.Errorf("object = %+v", obj)
	}
	_ = json.Unmarshal([]byte(`{"issue":{"key":"KORA-12/../x"}}`), &doc)
	if links := a.Objects("jira:issue_updated", doc); links != nil {
		t.Errorf("Objects for a bad key = %+v", links)
	}
}

func TestSchemaEvents(t *testing.T) {
	want := []string{"comment_created", "comment_deleted", "comment_updated", "jira:issue_created", "jira:issue_deleted", "jira:issue_updated"}
	got := slices.Sorted(maps.Keys(schemaEvents))
	if !slices.Equal(got, want) {
		t.Errorf("schema events = %v, want %v", got, want)
	}
}

func TestReferences(t *testing.T) {
	got := definition{}.References("feat/KORA-12-retry: fixes KORA-12, A-1, kora-13, xKORA-14 and X1-2")
	if !slices.Equal(got, []string{"KORA-12", "X1-2"}) {
		t.Errorf("References = %v, want KORA-12 and X1-2 once each", got)
	}
	for text, want := range map[string]string{"feat/KORA-12_retry": "KORA-12", "feat_OPS-3": "OPS-3", "OPS-4/OPS-5": "OPS-4,OPS-5", "ABC-1a": ""} {
		if got := strings.Join(definition{}.References(text), ","); got != want {
			t.Errorf("References(%q) = %q, want %q", text, got, want)
		}
	}
}
