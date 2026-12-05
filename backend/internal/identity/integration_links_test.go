package identity

import (
	"context"
	"errors"
	"io"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// fakeLinkStore keeps link rows in memory. The table's keys are held by the Postgres tests.
type fakeLinkStore struct {
	rows []IntegrationLink
	// emails maps a member's email to their user id and display name.
	emails map[string][2]string
	kept   []IntegrationRef
	// linkErr fails every Link.
	linkErr error
	// lostMatchErr makes MatchByEmail lose to another event, and the read that follows fail with it.
	lostMatchErr, readErr error
}

func (f *fakeLinkStore) Link(_ context.Context, l IntegrationLink) (IntegrationLink, error) {
	if f.linkErr != nil {
		return IntegrationLink{}, f.linkErr
	}
	l.Method, l.CreatedAt = LinkMethodLink, time.Unix(1700000000, 0)
	f.rows = append(f.rows, l)
	return l, nil
}

func (f *fakeLinkStore) MatchByEmail(_ context.Context, l IntegrationLink, email string) (IntegrationLink, string, bool, error) {
	if f.lostMatchErr != nil {
		f.readErr = f.lostMatchErr
		return IntegrationLink{}, "", false, nil
	}
	member, ok := f.emails[email]
	if !ok {
		return IntegrationLink{}, "", false, nil
	}
	l.Method, l.UserID = LinkMethodEmail, member[0]
	f.rows = append(f.rows, l)
	return l, member[1], true, nil
}

func (f *fakeLinkStore) Unlink(_ context.Context, _ string, in IntegrationRef, userID string) error {
	for i, row := range f.rows {
		if row.Integration == in.Name && row.IntegrationUID == in.UID && row.UserID == userID && row.Method == LinkMethodLink {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return nil
		}
	}
	return ErrLinkNotFound
}

func (f *fakeLinkStore) Sweep(_ context.Context, _ string, keep []IntegrationRef) (int, error) {
	f.kept = keep
	return 0, nil
}

func (f *fakeLinkStore) ListForUser(_ context.Context, _, userID string) ([]IntegrationLink, error) {
	var out []IntegrationLink
	for _, row := range f.rows {
		if row.UserID == userID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeLinkStore) ByExternalID(_ context.Context, _ string, in IntegrationRef, externalUserID string) (IntegrationLink, string, error) {
	if f.readErr != nil {
		return IntegrationLink{}, "", f.readErr
	}
	for _, row := range f.rows {
		if row.Integration == in.Name && row.IntegrationUID == in.UID && row.ExternalUserID == externalUserID {
			return row, "Name of " + row.UserID, nil
		}
	}
	return IntegrationLink{}, "", ErrLinkNotFound
}

func (f *fakeLinkStore) Members(context.Context, string, IntegrationRef, IntegrationMemberFilter) ([]IntegrationMember, int, error) {
	return []IntegrationMember{{ID: "usr-dana", Method: LinkMethodLink}, {ID: "usr-kim"}}, 2, nil
}

func (f *fakeLinkStore) Counts(_ context.Context, _ string, ins []IntegrationRef) (int, map[string]int, error) {
	linked := map[string]int{}
	for _, in := range ins {
		linked[in.Name] = 1
	}
	return 2, linked, nil
}

type fakeLinkStates map[string]LinkState

func (f fakeLinkStates) Store(_ context.Context, state string, data LinkState) error {
	f[state] = data
	return nil
}

func (f fakeLinkStates) Take(_ context.Context, state string) (LinkState, error) {
	data, ok := f[state]
	if !ok {
		return LinkState{}, ErrLinkStateNotFound
	}
	delete(f, state)
	return data, nil
}

// fakeIntegrations is the registry of one tenant, "t1".
type fakeIntegrations struct {
	entries []RegisteredIntegration
	secrets map[string]string
}

func (f *fakeIntegrations) Get(tenantID, name string) (RegisteredIntegration, bool) {
	for _, in := range f.entries {
		if tenantID == "t1" && in.Name == name {
			return in, true
		}
	}
	return RegisteredIntegration{}, false
}

func (f *fakeIntegrations) Linkable(tenantID string) []RegisteredIntegration {
	var out []RegisteredIntegration
	for _, in := range f.entries {
		if tenantID == "t1" && in.AccountLinking != nil {
			out = append(out, in)
		}
	}
	return out
}

func (f *fakeIntegrations) secret(key string) (string, error) {
	if v, ok := f.secrets[key]; ok {
		return v, nil
	}
	return "", ErrIntegrationSecretMissing
}

func (f *fakeIntegrations) ClientSecret(in RegisteredIntegration) (string, error) {
	return f.secret(in.Name + ".client-secret")
}

func (f *fakeIntegrations) BotToken(in RegisteredIntegration) (string, error) {
	return f.secret(in.Name + ".bot-token")
}

// fakeReader is an outside system. A code is the id of the account that signs
// in, and the access token it trades for is "token-of-<code>".
type fakeReader struct {
	organization string
	exchanges    []integrations.CodeExchange
	refuse       bool
	// accountErr fails every Account.
	accountErr error
}

func (f *fakeReader) Exchange(_ context.Context, x integrations.CodeExchange) (integrations.OAuthToken, error) {
	f.exchanges = append(f.exchanges, x)
	if f.refuse {
		return integrations.OAuthToken{}, integrations.ErrSignInRefused
	}
	return integrations.OAuthToken{AccessToken: "token-of-" + x.Code}, nil
}

func (f *fakeReader) Account(_ context.Context, _ string, token integrations.OAuthToken) (integrations.ExternalAccount, error) {
	if f.accountErr != nil {
		return integrations.ExternalAccount{}, f.accountErr
	}
	id := token.AccessToken[len("token-of-"):]
	return integrations.ExternalAccount{ID: id, DisplayName: "name-" + id, Organization: f.organization}, nil
}

// fakeMatcher is a fakeReader whose outside system reports verified emails.
type fakeMatcher struct {
	fakeReader
	emails map[string]string
	calls  int
	err    error
	// names are the senders' Slack names.
	names map[string]string
}

func (f *fakeMatcher) VerifiedEmail(_ context.Context, _, botToken, organization, externalUserID string) (string, string, bool, error) {
	f.calls++
	if f.err != nil || botToken != "xoxb-test" || organization != "T1" {
		return "", "", false, f.err
	}
	email, ok := f.emails[externalUserID]
	return email, "slack-" + externalUserID, ok, nil
}

// DisplayName answers from names.
func (f *fakeMatcher) DisplayName(_ context.Context, _, botToken, organization, externalUserID string) (string, error) {
	f.calls++
	if botToken != "xoxb-test" || organization != "T1" {
		return "", nil
	}
	return f.names[externalUserID], nil
}

type linkHarness struct {
	svc    *LinkService
	store  *fakeLinkStore
	states fakeLinkStates
	source *fakeIntegrations
	github *fakeReader
	slack  *fakeMatcher
}

func newLinkHarness() *linkHarness {
	h := &linkHarness{
		store:  &fakeLinkStore{emails: map[string][2]string{}},
		states: fakeLinkStates{},
		github: &fakeReader{},
		slack:  &fakeMatcher{fakeReader: fakeReader{organization: "T1"}, emails: map[string]string{}},
		source: &fakeIntegrations{
			entries: []RegisteredIntegration{
				{TenantID: "t1", Name: "github-example-org", UID: "uid-gh", Provider: "github", DisplayName: "example-org", AccountLinking: &AccountLinking{
					ClientID: "Iv1.abc", ExternalAccount: "example-org", AuthorizeURL: "https://github.example/login/oauth/authorize",
					TokenURL: "https://github.example/token", APIURL: "https://api.github.example",
				}},
				{TenantID: "t1", Name: "no-linking", UID: "uid-nl", Provider: "github"},
				{TenantID: "t1", Name: "slack-engineering", UID: "uid-sl", Provider: "slack", DisplayName: "Engineering", AccountLinking: &AccountLinking{
					ClientID: "401.501", EmailMatching: true, ExternalAccount: "T1", AuthorizeURL: "https://slack.example/authorize?existing=1",
					TokenURL: "https://slack.example/token", APIURL: "https://slack.example/api",
				}},
			},
			secrets: map[string]string{
				"github-example-org.client-secret": "gh-secret", "slack-engineering.client-secret": "sl-secret", "slack-engineering.bot-token": "xoxb-test",
			},
		},
	}
	providers := map[string]LinkProvider{
		"github": {Reader: h.github},
		"slack":  {OAuth: integrations.OAuthConfig{Scopes: []string{"users:read"}, ScopeParam: "user_scope", OrganizationParam: "team"}, Reader: h.slack},
	}
	h.svc = NewLinkService(h.source, func(p, _ string, _ map[string]string) (LinkProvider, bool) { v, ok := providers[p]; return v, ok },
		h.states, h.store, "https://console.example/integrations/callback",
		func(raw string) bool { return raw == "token-of-platform" }, logging.NewLoggerWithOutput(io.Discard))
	return h
}

// start begins a link and returns the state the authorize URL carries.
func (h *linkHarness) start(t *testing.T, userID, integration string) string {
	t.Helper()
	raw, err := h.svc.Start(context.Background(), "t1", userID, integration, "/profile")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("authorize URL %q: %v", raw, err)
	}
	return u.Query().Get("state")
}

func TestLinkService_StartBuildsTheAuthorizeURL(t *testing.T) {
	h := newLinkHarness()
	ctx := context.Background()

	raw, err := h.svc.Start(ctx, "t1", "usr-dana", "slack-engineering", "")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if u.Host != "slack.example" || u.Path != "/authorize" || q.Get("existing") != "1" {
		t.Errorf("authorize URL = %q, want the registry's URL with its query kept", raw)
	}
	for key, want := range map[string]string{
		"client_id": "401.501", "redirect_uri": "https://console.example/integrations/callback",
		"response_type": "code", "user_scope": "users:read", "team": "T1",
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	// Slack's v2 flow reads scope as bot scopes. The link asks for none.
	if q.Has("scope") {
		t.Errorf("authorize URL = %q, want user scopes only", raw)
	}
	state := q.Get("state")
	want := LinkState{TenantID: "t1", UserID: "usr-dana", Integration: "slack-engineering", IntegrationUID: "uid-sl", ReturnTo: "/profile"}
	if len(state) < 43 || h.states[state] != want {
		t.Errorf("state %q stored as %+v, want %+v", state, h.states[state], want)
	}

	// GitHub's web flow has no scope and no organization parameter.
	raw, _ = h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile")
	u, _ = url.Parse(raw)
	if u.Query().Has("scope") || u.Query().Has("team") {
		t.Errorf("github authorize URL = %q, want no scope and no team", raw)
	}

	for _, tc := range []struct {
		tenant, integration, returnTo string
		want                          error
	}{
		{"t1", "missing", "/profile", ErrIntegrationNotFound},
		{"t1", "no-linking", "/profile", ErrLinkingNotSupported},
		{"t1", "github-example-org", `/\evil.example`, ErrInvalidReturnTo},
		{"t1", "github-example-org", "profile", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/x/..", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/%2F/evil.example", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/%5cevil.example", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/a/..?x", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/a/..#x", ErrInvalidReturnTo},
		{"t1", "github-example-org", "/profile?next=%2Fintegrations&tab=a.b", nil},
	} {
		if _, err := h.svc.Start(ctx, tc.tenant, "usr-dana", tc.integration, tc.returnTo); !errors.Is(err, tc.want) {
			t.Errorf("Start(%s, %s, %q) = %v, want %v", tc.tenant, tc.integration, tc.returnTo, err, tc.want)
		}
	}
}

func TestLinkService_StartSendsExtraParams(t *testing.T) {
	h := newLinkHarness()
	ctx := context.Background()
	set := func(extra map[string]string) {
		h.svc.providers = func(p, _ string, _ map[string]string) (LinkProvider, bool) {
			return LinkProvider{OAuth: integrations.OAuthConfig{Scopes: []string{"read"}, ExtraParams: extra, OrganizationParam: "team"}, Reader: h.github}, true
		}
	}

	set(map[string]string{"audience": "api.atlassian.com", "prompt": "consent"})
	raw, err := h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	u, _ := url.Parse(raw)
	if u.Query().Get("audience") != "api.atlassian.com" || u.Query().Get("prompt") != "consent" || u.Query().Get("client_id") != "Iv1.abc" {
		t.Errorf("authorize URL = %q, want audience and prompt added and client_id kept", raw)
	}
}

var errStoreDown = errors.New("store is down")

// failingStates refuses every state.
type failingStates struct{}

func (failingStates) Store(context.Context, string, LinkState) error { return errStoreDown }

func (failingStates) Take(context.Context, string) (LinkState, error) {
	return LinkState{}, errStoreDown
}

// A link that cannot keep or take its state reaches no outside system.
func TestLinkService_StateStoreFailures(t *testing.T) {
	h := newLinkHarness()
	h.svc.states = failingStates{}
	ctx := context.Background()
	if raw, err := h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile"); !errors.Is(err, errStoreDown) || raw != "" {
		t.Errorf("Start with the state store down = %q, %v, want no URL and the store's error", raw, err)
	}
	if _, _, err := h.svc.Complete(ctx, "t1", "usr-dana", "583231", "state"); !errors.Is(err, errStoreDown) {
		t.Errorf("Complete with the state store down = %v, want the store's error", err)
	}
	if len(h.github.exchanges) != 0 || len(h.store.rows) != 0 {
		t.Errorf("a link with no state reached the outside system or stored a row")
	}
	// A provider this build has no account linking for cannot start a link.
	h = newLinkHarness()
	h.source.entries[0].Provider = "bitbucket"
	if _, err := h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile"); !errors.Is(err, ErrLinkingNotSupported) {
		t.Errorf("Start for an unknown provider = %v, want ErrLinkingNotSupported", err)
	}
	// A sign-in page with another scheme is never handed to the console.
	h = newLinkHarness()
	h.source.entries[0].AccountLinking.AuthorizeURL = "httpx://github.example/login/oauth/authorize"
	if _, err := h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile"); !errors.Is(err, ErrLinkingUnavailable) {
		t.Errorf("Start with an httpx authorize URL = %v, want ErrLinkingUnavailable", err)
	}
	// With no callback URL a link cannot start and stores no state.
	h = newLinkHarness()
	h.svc.callbackURL = ""
	if _, err := h.svc.Start(ctx, "t1", "usr-dana", "github-example-org", "/profile"); !errors.Is(err, ErrLinkingUnavailable) || len(h.states) != 0 {
		t.Errorf("Start with no callback URL = %v, states %v, want ErrLinkingUnavailable and none", err, h.states)
	}
}

func TestLinkService_CompleteLinksTheAccount(t *testing.T) {
	h := newLinkHarness()
	ctx := context.Background()
	state := h.start(t, "usr-dana", "github-example-org")

	link, returnTo, err := h.svc.Complete(ctx, "t1", "usr-dana", "583231", state)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if link.State != linkStateLinked || link.ExternalDisplayName == nil || *link.ExternalDisplayName != "name-583231" || link.Integration != "github-example-org" ||
		link.Provider != "github" || link.DisplayName != "example-org" || link.LinkedAt == nil || returnTo != "/profile" {
		t.Errorf("Complete = %+v, %q", link, returnTo)
	}
	wantExchange := integrations.CodeExchange{
		TokenURL: "https://github.example/token", ClientID: "Iv1.abc", ClientSecret: "gh-secret",
		Code: "583231", RedirectURI: "https://console.example/integrations/callback",
	}
	if len(h.github.exchanges) != 1 || h.github.exchanges[0] != wantExchange {
		t.Errorf("exchange = %+v, want %+v", h.github.exchanges, wantExchange)
	}
	row := h.store.rows[0]
	if row.UserID != "usr-dana" || row.ExternalUserID != "583231" || row.IntegrationUID != "uid-gh" || row.Provider != "github" || row.TenantID != "t1" {
		t.Errorf("stored row = %+v", row)
	}
}

func TestLinkService_CompleteRefusals(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		// arrange changes the harness after the link started, and may return
		// the caller that completes it.
		arrange func(h *linkHarness) (tenant, user string)
		want    error
	}{
		{"another user's state", func(*linkHarness) (string, string) { return "t1", "usr-kim" }, ErrLinkStateOtherUser},
		{"the user's state in another tenant", func(*linkHarness) (string, string) { return "t2", "usr-dana" }, ErrLinkStateOtherUser},
		{"the integration was declared again", func(h *linkHarness) (string, string) {
			h.source.entries[2].UID = "uid-sl-2"
			return "t1", "usr-dana"
		}, ErrInvalidLinkState},
		{"the client secret is not mounted", func(h *linkHarness) (string, string) {
			delete(h.source.secrets, "slack-engineering.client-secret")
			return "t1", "usr-dana"
		}, ErrLinkingUnavailable},
		{"the outside system refuses the code", func(h *linkHarness) (string, string) {
			h.slack.refuse = true
			return "t1", "usr-dana"
		}, integrations.ErrSignInRefused},
		{"the token endpoint answers with a platform token", func(h *linkHarness) (string, string) {
			h.svc.isPlatformToken = func(string) bool { return true }
			return "t1", "usr-dana"
		}, ErrPlatformTokenReturned},
		{"the account read fails", func(h *linkHarness) (string, string) {
			h.slack.accountErr = integrations.ErrSignInRefused
			return "t1", "usr-dana"
		}, integrations.ErrSignInRefused},
		{"the store fails", func(h *linkHarness) (string, string) {
			h.store.linkErr = errStoreDown
			return "t1", "usr-dana"
		}, errStoreDown},
		{"an account of another workspace", func(h *linkHarness) (string, string) {
			h.slack.organization = "T2"
			return "t1", "usr-dana"
		}, ErrWrongOrganization},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLinkHarness()
			state := h.start(t, "usr-dana", "slack-engineering")
			tenant, user := tt.arrange(h)

			if _, _, err := h.svc.Complete(ctx, tenant, user, "U1", state); !errors.Is(err, tt.want) {
				t.Fatalf("Complete = %v, want %v", err, tt.want)
			}
			if len(h.store.rows) != 0 {
				t.Errorf("a refused callback stored a row: %+v", h.store.rows)
			}
		})
	}

	// An unknown state reaches neither the registry nor the outside system.
	h := newLinkHarness()
	if _, _, err := h.svc.Complete(ctx, "t1", "usr-dana", "U1", "never-issued"); !errors.Is(err, ErrInvalidLinkState) {
		t.Errorf("Complete with an unknown state = %v, want ErrInvalidLinkState", err)
	}
	if len(h.slack.exchanges)+len(h.github.exchanges) != 0 {
		t.Error("an unknown state reached the outside system")
	}
}

// fakeMembers is a fakeReader whose sign-in names no workspace, so identity
// asks it for membership with the bot token.
type fakeMembers struct {
	fakeReader
	members map[string]bool
	err     error
	asked   []string
}

func (f *fakeMembers) IsMember(_ context.Context, _, botToken, organization, externalUserID string) (bool, error) {
	f.asked = append(f.asked, botToken+" "+organization+" "+externalUserID)
	return f.members[externalUserID], f.err
}

// A provider whose sign-in names no workspace links only a member of the
// integration's workspace, read with the workspace token.
func TestLinkService_CompleteChecksMembership(t *testing.T) {
	ctx := context.Background()
	errPlaneDown := errors.New("plane is down")
	tests := []struct {
		name      string
		code      string
		removeBot bool
		err       error
		want      error
	}{
		{name: "a member", code: "u-member"},
		{name: "not a member", code: "u-other", want: ErrWrongOrganization},
		{name: "the member read fails", code: "u-member", err: errPlaneDown, want: integrations.ErrSignInRefused},
		{name: "no workspace token", code: "u-member", removeBot: true, want: ErrLinkingUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLinkHarness()
			reader := &fakeMembers{members: map[string]bool{"u-member": true}, err: tt.err}
			h.source.entries = append(h.source.entries, RegisteredIntegration{
				TenantID: "t1", Name: "plane-kora", UID: "uid-pl", Provider: "plane", AccountLinking: &AccountLinking{
					ClientID: "pl-client", ExternalAccount: "kora", AuthorizeURL: "https://plane.example/auth/o/authorize-app/",
					TokenURL: "https://plane.example/auth/o/token/", APIURL: "https://plane.example",
				},
			})
			h.source.secrets["plane-kora.client-secret"] = "pl-secret"
			if !tt.removeBot {
				h.source.secrets["plane-kora.bot-token"] = "plane_api_token"
			}
			h.svc.providers = func(p, _ string, _ map[string]string) (LinkProvider, bool) {
				return LinkProvider{Reader: reader}, p == "plane"
			}
			state := h.start(t, "usr-dana", "plane-kora")
			_, _, err := h.svc.Complete(ctx, "t1", "usr-dana", tt.code, state)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Complete = %v, want %v", err, tt.want)
			}
			if stored := len(h.store.rows) == 1; stored != (tt.want == nil) {
				t.Errorf("stored rows = %+v", h.store.rows)
			}
			if !tt.removeBot && (len(reader.asked) != 1 || reader.asked[0] != "plane_api_token kora "+tt.code) {
				t.Errorf("membership asked %q, want once with the workspace token", reader.asked)
			}
		})
	}
}

func TestLinkService_Resolve(t *testing.T) {
	ctx := context.Background()
	linked := IntegrationLink{Integration: "slack-engineering", IntegrationUID: "uid-sl", ExternalUserID: "U1", UserID: "usr-dana", Method: LinkMethodLink, Roles: []string{"platform-admin"}, Member: true}
	byEmail := IntegrationLink{Integration: "slack-engineering", IntegrationUID: "uid-sl", ExternalUserID: "U3", UserID: "usr-sam", Method: LinkMethodEmail, Roles: []string{"platform-admin"}}

	tests := []struct {
		name          string
		integration   string
		sender        string
		emailMatching bool
		want          ResolvedSender
		wantCalls     int
	}{
		{"a linked account", "slack-engineering", "U1", false, ResolvedSender{UserID: "usr-dana", DisplayName: "Name of usr-dana", Method: "link", Roles: []string{"platform-admin"}, Member: true}, 0},
		{"a stored email match", "slack-engineering", "U3", true, ResolvedSender{UserID: "usr-sam", DisplayName: "Name of usr-sam", Method: "email"}, 0},
		{"a stored email match with email matching off", "slack-engineering", "U3", false, unresolved, 1},
		{"a new sender with a matching verified email", "slack-engineering", "U2", true, ResolvedSender{UserID: "usr-kim", DisplayName: "Kim Wells", Method: "email", ExternalName: "slack-U2"}, 1},
		{"the same sender with email matching off", "slack-engineering", "U2", false, unresolved, 1},
		{"an unmatched sender named by Slack", "slack-engineering", "U7", false, ResolvedSender{Method: "none", ExternalName: "Sam Ortiz"}, 1},
		// One read of the sender gives the email and the name.
		{"a sender with no confirmed email", "slack-engineering", "U7", true, ResolvedSender{Method: "none", ExternalName: "slack-U7"}, 1},
		{"a confirmed email no member has", "slack-engineering", "U5", true, ResolvedSender{Method: "none", ExternalName: "slack-U5"}, 1},
		{"an integration with linking off", "no-linking", "U1", true, unresolved, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLinkHarness()
			h.store.rows = []IntegrationLink{linked, byEmail}
			h.store.emails = map[string][2]string{"kim.wells@example.org": {"usr-kim", "Kim Wells"}}
			h.slack.emails = map[string]string{"U2": "kim.wells@example.org", "U5": "nobody@example.org"}
			h.slack.names = map[string]string{"U7": "Sam Ortiz"}
			for i := range h.source.entries {
				if al := h.source.entries[i].AccountLinking; al != nil {
					al.EmailMatching = tt.emailMatching
				}
			}

			got, err := h.svc.Resolve(ctx, "t1", tt.integration, tt.sender)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Resolve = %+v, %v, want %+v", got, err, tt.want)
			}
			if h.slack.calls != tt.wantCalls {
				t.Errorf("calls to the outside system = %d, want %d", h.slack.calls, tt.wantCalls)
			}
		})
	}

	// A failed read, and a missing bot token, are errors and store nothing.
	h := newLinkHarness()
	h.slack.err = errors.New("slack is down")
	if _, err := h.svc.Resolve(ctx, "t1", "slack-engineering", "U2"); !errors.Is(err, ErrSenderLookupFailed) {
		t.Errorf("Resolve with the outside system down = %v, want ErrSenderLookupFailed", err)
	}
	delete(h.source.secrets, "slack-engineering.bot-token")
	if _, err := h.svc.Resolve(ctx, "t1", "slack-engineering", "U2"); !errors.Is(err, ErrIntegrationSecretMissing) {
		t.Errorf("Resolve with no bot token = %v, want ErrIntegrationSecretMissing", err)
	}
	if len(h.store.rows) != 0 {
		t.Errorf("a failed resolve stored %+v", h.store.rows)
	}

	// A match another event stored first is read again, and a failed read is an error.
	h = newLinkHarness()
	h.slack.emails = map[string]string{"U2": "kim.wells@example.org"}
	h.store.lostMatchErr = errStoreDown
	if _, err := h.svc.Resolve(ctx, "t1", "slack-engineering", "U2"); !errors.Is(err, errStoreDown) {
		t.Errorf("Resolve with the store down after a lost match = %v, want the store's error", err)
	}
}

// Identity fills an unnamed profile with the subject. A member named by the
// subject is matched with no name.
func TestLinkService_ResolveLeavesOutTheSubject(t *testing.T) {
	h := newLinkHarness()
	h.store.emails = map[string][2]string{"kim.wells@example.org": {"usr-kim", "usr-kim"}}
	h.slack.emails = map[string]string{"U2": "kim.wells@example.org"}

	want := ResolvedSender{UserID: "usr-kim", Method: LinkMethodEmail, ExternalName: "slack-U2"}
	if got, err := h.svc.Resolve(context.Background(), "t1", "slack-engineering", "U2"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve = %+v, %v, want %+v", got, err, want)
	}
}

func TestLinkService_ListHidesRowsNotInUse(t *testing.T) {
	h := newLinkHarness()
	h.store.rows = []IntegrationLink{
		{Integration: "github-example-org", IntegrationUID: "uid-old", ExternalUserID: "1", UserID: "usr-dana", Method: LinkMethodLink},
		{Integration: "slack-engineering", IntegrationUID: "uid-sl", ExternalUserID: "U1", ExternalDisplayName: "dana", UserID: "usr-dana", Method: LinkMethodEmail},
	}
	links, err := h.svc.List(context.Background(), "t1", "usr-dana")
	if err != nil || len(links) != 2 {
		t.Fatalf("List = %+v, %v", links, err)
	}
	if links[0].State != linkStateNone || links[1].State != linkStateEmail || *links[1].ExternalDisplayName != "dana" {
		t.Errorf("List = %+v, want none for the earlier resource and email for the match", links)
	}
	h.source.entries[2].AccountLinking.EmailMatching = false
	links, _ = h.svc.List(context.Background(), "t1", "usr-dana")
	if links[1].State != linkStateNone {
		t.Errorf("an email match shows with email matching off: %+v", links[1])
	}
}

func TestLinkService_MembersAndCounts(t *testing.T) {
	h := newLinkHarness()
	ctx := context.Background()
	page, err := h.svc.Members(ctx, "t1", "slack-engineering", IntegrationMemberFilter{Page: 1, Limit: 20})
	if err != nil || page.Total != 2 || page.Linked != 1 || len(page.Members) != 2 {
		t.Errorf("Members = %+v, %v", page, err)
	}
	if _, err := h.svc.Members(ctx, "t1", "missing", IntegrationMemberFilter{Page: 1, Limit: 20}); !errors.Is(err, ErrIntegrationNotFound) {
		t.Errorf("Members of an unknown integration = %v, want ErrIntegrationNotFound", err)
	}
	if err := h.svc.Unlink(ctx, "t1", "usr-dana", "missing"); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("Unlink of an unknown integration = %v, want ErrLinkNotFound", err)
	}
	// The counts cover the integrations that support linking.
	members, linked, err := h.svc.Counts(ctx, "t1")
	if err != nil || members != 2 || len(linked) != 2 || linked["github-example-org"] != 1 || linked["slack-engineering"] != 1 {
		t.Errorf("Counts = %d, %v, %v", members, linked, err)
	}
}
