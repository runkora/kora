package identity

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Account links relate a person's account in an outside system to their kora
// user. See docs/adr/2026-12-01-integration-account-links-and-run-attribution.md.

var (
	// ErrIntegrationNotFound is returned for an integration the tenant has not declared.
	ErrIntegrationNotFound = errors.New("integration not found")
	// ErrLinkingNotSupported is returned for an integration with account linking off.
	ErrLinkingNotSupported = errors.New("the integration does not support account linking")
	// ErrLinkingUnavailable is returned when account linking is declared and
	// identity lacks the callback URL or the sign-in client secret.
	ErrLinkingUnavailable = errors.New("account linking is not configured")
	// ErrInvalidReturnTo is returned for a return_to that is not a path on the console.
	ErrInvalidReturnTo = errors.New("return_to must be a relative path")
	// ErrInvalidLinkState is returned for a state that is unknown, expired,
	// used, or issued for an integration that has since been replaced.
	ErrInvalidLinkState = errors.New("the link state is not valid")
	// ErrLinkStateOtherUser is returned when the caller did not start the link.
	ErrLinkStateOtherUser = errors.New("the link was started by another user")
	// ErrWrongOrganization is returned when the person signed in to an outside
	// account the integration does not connect.
	ErrWrongOrganization = errors.New("the account belongs to another organization")
	// ErrPlatformTokenReturned is returned when a declared token endpoint
	// answers with a token identity signed. It is never sent on.
	ErrPlatformTokenReturned = errors.New("the token endpoint returned a platform token")
	// ErrSenderLookupFailed is returned when email matching cannot read the
	// sender from the outside system.
	ErrSenderLookupFailed = errors.New("the outside system did not answer the sender lookup")
	// ErrObjectKeyLookupFailed is returned when the outside system does not
	// answer the read of an object's key.
	ErrObjectKeyLookupFailed = errors.New("the outside system did not answer the object key lookup")
)

// Link states the API reports.
const (
	linkStateLinked = "linked"
	linkStateEmail  = "email"
	linkStateNone   = "none"
)

// webScheme matches the two schemes a sign-in page may use.
var webScheme = regexp.MustCompile(`^https?$`)

// defaultLinkReturnTo is where the console sends a person after a link when
// the start request names no path.
const defaultLinkReturnTo = "/profile"

// linkStore is the storage the link service uses.
type linkStore interface {
	Link(ctx context.Context, l IntegrationLink) (IntegrationLink, error)
	MatchByEmail(ctx context.Context, l IntegrationLink, email string) (IntegrationLink, string, bool, error)
	Unlink(ctx context.Context, tenantID string, in IntegrationRef, userID string) error
	Sweep(ctx context.Context, tenantID string, keep []IntegrationRef) (int, error)
	ListForUser(ctx context.Context, tenantID, userID string) ([]IntegrationLink, error)
	ByExternalID(ctx context.Context, tenantID string, in IntegrationRef, externalUserID string) (IntegrationLink, string, error)
	Members(ctx context.Context, tenantID string, in IntegrationRef, f IntegrationMemberFilter) ([]IntegrationMember, int, error)
	Counts(ctx context.Context, tenantID string, ins []IntegrationRef) (int, map[string]int, error)
}

// linkStates holds the state of a sign-in between start and callback.
type linkStates interface {
	Store(ctx context.Context, state string, data LinkState) error
	Take(ctx context.Context, state string) (LinkState, error)
}

// integrationSource is the declared integrations and their mounted secrets.
type integrationSource interface {
	Get(tenantID, name string) (RegisteredIntegration, bool)
	Linkable(tenantID string) []RegisteredIntegration
	ClientSecret(in RegisteredIntegration) (string, error)
	BotToken(in RegisteredIntegration) (string, error)
}

// LinkProvider is what one provider's integration gives account linking.
type LinkProvider struct {
	// OAuth is the provider's sign-in. The service reads its scopes and
	// organization parameter, and takes each integration's URLs from the registry.
	OAuth  integrations.OAuthConfig
	Reader integrations.AccountReader
}

// LinkProviders returns the account linking of a provider that supports it.
// The reader calls only the endpoints an Integration in namespace may declare,
// and reaches a Service of that namespace only at its pinned address.
type LinkProviders func(provider, namespace string, pins map[string]string) (LinkProvider, bool)

// LinkService links outside accounts to kora users and resolves a sender to
// the user behind it. Nothing here grants access. A check button press acts
// with the grants of the user a link names (docs/adr/2026-12-05-integration-feedback.md).
type LinkService struct {
	integrations integrationSource
	providers    LinkProviders
	states       linkStates
	links        linkStore
	callbackURL  string
	// isPlatformToken reports whether identity signed the token.
	isPlatformToken func(raw string) bool
	logger          logging.Logger
	objectKeys      *objectKeyCache
}

// NewLinkService returns the link service. callbackURL is the console route
// the outside system redirects to after a sign-in. isPlatformToken guards
// against a declared token endpoint that points back at the platform.
func NewLinkService(source integrationSource, providers LinkProviders, states linkStates, links linkStore, callbackURL string, isPlatformToken func(string) bool, logger logging.Logger) *LinkService {
	return &LinkService{
		integrations: source, providers: providers, states: states, links: links,
		callbackURL: callbackURL, isPlatformToken: isPlatformToken, logger: logger,
		objectKeys: newObjectKeyCache(),
	}
}

// UserLink is a person's link state in one integration.
type UserLink struct {
	Integration         string     `json:"integration"`
	Provider            string     `json:"provider"`
	DisplayName         string     `json:"display_name"`
	State               string     `json:"state"`
	ExternalDisplayName *string    `json:"external_display_name,omitempty"`
	LinkedAt            *time.Time `json:"linked_at,omitempty"`
}

func userLink(in RegisteredIntegration, row *IntegrationLink) UserLink {
	out := UserLink{Integration: in.Name, Provider: in.Provider, DisplayName: in.DisplayName, State: linkStateNone}
	if row == nil || !inUse(in, *row) {
		return out
	}
	out.State = linkStateLinked
	if row.Method == LinkMethodEmail {
		out.State = linkStateEmail
	}
	out.ExternalDisplayName, out.LinkedAt = &row.ExternalDisplayName, &row.CreatedAt
	return out
}

// inUse reports whether a row counts for the integration as it is declared
// now. A row of an earlier resource with the same name does not, and an email
// match counts only while email matching is on.
func inUse(in RegisteredIntegration, row IntegrationLink) bool {
	ref := in.ref()
	return row.IntegrationUID == ref.UID && (row.Method == LinkMethodLink || ref.EmailMatching)
}

// List returns the user's link state for each integration in the tenant that
// supports linking.
func (s *LinkService) List(ctx context.Context, tenantID, userID string) ([]UserLink, error) {
	rows, err := s.links.ListForUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	byIntegration := make(map[string]*IntegrationLink, len(rows))
	for i := range rows {
		byIntegration[rows[i].Integration] = &rows[i]
	}
	linkable := s.integrations.Linkable(tenantID)
	out := make([]UserLink, 0, len(linkable))
	for _, in := range linkable {
		out = append(out, userLink(in, byIntegration[in.Name]))
	}
	return out, nil
}

// linkable returns the tenant's integration and its provider's account linking.
func (s *LinkService) linkable(tenantID, name string) (RegisteredIntegration, LinkProvider, error) {
	in, ok := s.integrations.Get(tenantID, name)
	if !ok {
		return RegisteredIntegration{}, LinkProvider{}, ErrIntegrationNotFound
	}
	if in.AccountLinking == nil {
		return RegisteredIntegration{}, LinkProvider{}, ErrLinkingNotSupported
	}
	provider, ok := s.providers(in.Provider, in.Namespace, in.EndpointPins)
	if !ok {
		return RegisteredIntegration{}, LinkProvider{}, ErrLinkingNotSupported
	}
	return in, provider, nil
}

// Start stores a state bound to the user and returns the outside system's
// sign-in URL that carries it.
func (s *LinkService) Start(ctx context.Context, tenantID, userID, integration, returnTo string) (string, error) {
	in, provider, err := s.linkable(tenantID, integration)
	if err != nil {
		return "", err
	}
	if returnTo == "" {
		returnTo = defaultLinkReturnTo
	}
	if !isRelativePath(returnTo) {
		return "", ErrInvalidReturnTo
	}
	authorize, err := url.Parse(in.AccountLinking.AuthorizeURL)
	if err != nil || authorize.Host == "" || !webScheme.MatchString(authorize.Scheme) || s.callbackURL == "" {
		return "", ErrLinkingUnavailable
	}
	cfg := provider.OAuth
	scopeParam := cmp.Or(cfg.ScopeParam, "scope")
	state, err := randomToken(32)
	if err != nil {
		return "", err
	}
	if err := s.states.Store(ctx, state, LinkState{
		TenantID: tenantID, UserID: userID, Integration: in.Name, IntegrationUID: in.UID, ReturnTo: returnTo,
	}); err != nil {
		return "", err
	}

	q := authorize.Query()
	q.Set("response_type", "code")
	q.Set("client_id", in.AccountLinking.ClientID)
	q.Set("redirect_uri", s.callbackURL)
	q.Set("state", state)
	if len(cfg.Scopes) > 0 {
		q.Set(scopeParam, strings.Join(cfg.Scopes, " "))
	}
	if cfg.OrganizationParam != "" && in.AccountLinking.ExternalAccount != "" {
		q.Set(cfg.OrganizationParam, in.AccountLinking.ExternalAccount)
	}
	setExtraParams(q, cfg.ExtraParams)
	authorize.RawQuery = q.Encode()
	return authorize.String(), nil
}

// setExtraParams adds a provider's extra authorize parameters to q. The
// integrations package refuses a reserved key when the definition registers.
func setExtraParams(q url.Values, extra map[string]string) {
	for key, value := range extra {
		q.Set(key, value)
	}
}

// isRelativePath reports whether p is a path on the console and nothing a
// browser would read as another origin, as given or after it is decoded or
// normalized.
func isRelativePath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\r\n\t") {
		return false
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return false
	}
	// The query and the fragment do not choose the origin.
	path, _, _ := strings.Cut(p, "?")
	path, _, _ = strings.Cut(path, "#")
	path = strings.ToLower(path)
	for _, bad := range []string{"//", "%2f", "%5c", "%2e"} {
		if strings.Contains(path, bad) {
			return false
		}
	}
	return !strings.Contains(path+"/", "/./") && !strings.Contains(path+"/", "/../")
}

// Complete finishes the sign-in the user started. It takes the state, reads
// the outside account with the exchanged token and stores the link. The token
// is dropped when the call returns.
func (s *LinkService) Complete(ctx context.Context, tenantID, userID, code, state string) (UserLink, string, error) {
	st, err := s.states.Take(ctx, state)
	if errors.Is(err, ErrLinkStateNotFound) {
		return UserLink{}, "", ErrInvalidLinkState
	}
	if err != nil {
		return UserLink{}, "", err
	}
	if st.TenantID != tenantID || st.UserID != userID {
		return UserLink{}, "", ErrLinkStateOtherUser
	}
	in, provider, err := s.linkable(tenantID, st.Integration)
	if err != nil || in.UID != st.IntegrationUID {
		return UserLink{}, "", ErrInvalidLinkState
	}
	secret, err := s.integrations.ClientSecret(in)
	if err != nil {
		return UserLink{}, "", fmt.Errorf("%w: %w", ErrLinkingUnavailable, err)
	}

	token, err := provider.Reader.Exchange(ctx, integrations.CodeExchange{
		TokenURL: in.AccountLinking.TokenURL, ClientID: in.AccountLinking.ClientID, ClientSecret: secret,
		Code: code, RedirectURI: s.callbackURL,
	})
	if err != nil {
		return UserLink{}, "", err
	}
	if s.isPlatformToken(token.AccessToken) {
		return UserLink{}, "", ErrPlatformTokenReturned
	}
	account, err := provider.Reader.Account(ctx, in.AccountLinking.APIURL, token)
	if err != nil {
		return UserLink{}, "", err
	}
	if account.Organization != "" && account.Organization != in.AccountLinking.ExternalAccount {
		return UserLink{}, "", ErrWrongOrganization
	}
	if err = s.checkMember(ctx, in, provider, account.ID); err != nil {
		return UserLink{}, "", err
	}

	row, err := s.links.Link(ctx, IntegrationLink{
		TenantID: tenantID, Integration: in.Name, IntegrationUID: in.UID, Provider: in.Provider,
		ExternalUserID: account.ID, ExternalDisplayName: displayName(account.DisplayName), UserID: userID,
	})
	if err != nil {
		return UserLink{}, "", err
	}
	return userLink(in, &row), st.ReturnTo, nil
}

// checkMember refuses an account outside the integration's outside account,
// for a provider whose sign-in does not name that account.
func (s *LinkService) checkMember(ctx context.Context, in RegisteredIntegration, provider LinkProvider, externalUserID string) error {
	checker, ok := provider.Reader.(integrations.MemberChecker)
	if !ok {
		return nil
	}
	botToken, err := s.integrations.BotToken(in)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrLinkingUnavailable, err)
	}
	member, err := checker.IsMember(ctx, in.AccountLinking.APIURL, botToken, in.AccountLinking.ExternalAccount, externalUserID)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", integrations.ErrSignInRefused, err)
	case !member:
		return ErrWrongOrganization
	}
	return nil
}

// Unlink removes the user's sign-in link in the integration.
func (s *LinkService) Unlink(ctx context.Context, tenantID, userID, integration string) error {
	in, ok := s.integrations.Get(tenantID, integration)
	if !ok {
		return ErrLinkNotFound
	}
	return s.links.Unlink(ctx, tenantID, in.ref(), userID)
}

// MemberPage is one page of a tenant's members with their link in an integration.
type MemberPage struct {
	Members []IntegrationMember
	// Total is how many members match the filter. Linked is how many tenant
	// members have an account in the integration.
	Total  int
	Linked int
}

// Members returns the tenant's members with their link in the integration.
func (s *LinkService) Members(ctx context.Context, tenantID, integration string, f IntegrationMemberFilter) (MemberPage, error) {
	in, ok := s.integrations.Get(tenantID, integration)
	if !ok {
		return MemberPage{}, ErrIntegrationNotFound
	}
	members, total, err := s.links.Members(ctx, tenantID, in.ref(), f)
	if err != nil {
		return MemberPage{}, err
	}
	_, linked, err := s.links.Counts(ctx, tenantID, []IntegrationRef{in.ref()})
	if err != nil {
		return MemberPage{}, err
	}
	return MemberPage{Members: members, Total: total, Linked: linked[in.Name]}, nil
}

// Counts returns the number of tenant members and, for each integration that
// supports linking, the number with an account in it.
func (s *LinkService) Counts(ctx context.Context, tenantID string) (int, map[string]int, error) {
	linkable := s.integrations.Linkable(tenantID)
	refs := make([]IntegrationRef, len(linkable))
	for i, in := range linkable {
		refs[i] = in.ref()
	}
	return s.links.Counts(ctx, tenantID, refs)
}

// ResolvedSender is the kora user behind an outside account. Method is
// "none", with no user, for a sender with no match. ExternalName is the outside
// account's own name, when identity knows it. Roles are the linked user's
// roles from their last sign-in, and Member reports that the user has a
// profile and a live session in the tenant. Both are set for a link only.
type ResolvedSender struct {
	UserID       string   `json:"user_id,omitempty"`
	DisplayName  string   `json:"display_name,omitempty"`
	Method       string   `json:"method"`
	ExternalName string   `json:"external_name,omitempty"`
	Roles        []string `json:"roles,omitempty"`
	Member       bool     `json:"member,omitempty"`
}

var unresolved = ResolvedSender{Method: linkStateNone}

// Resolve returns the user linked to the outside account. With email matching
// on, a sender with no row is matched by the email the outside system has
// confirmed, and the match is stored.
func (s *LinkService) Resolve(ctx context.Context, tenantID, integration, externalUserID string) (ResolvedSender, error) {
	in, ok := s.integrations.Get(tenantID, integration)
	if !ok || in.AccountLinking == nil || externalUserID == "" {
		return unresolved, nil
	}
	row, name, err := s.links.ByExternalID(ctx, tenantID, in.ref(), externalUserID)
	if err == nil {
		if !inUse(in, row) {
			return s.unmatched(ctx, in, externalUserID), nil
		}
		return matchedSender(row, name), nil
	}
	if !errors.Is(err, ErrLinkNotFound) {
		return ResolvedSender{}, err
	}
	if in.AccountLinking.EmailMatching {
		if sender, asked, err := s.matchByEmail(ctx, in, externalUserID); err != nil || asked {
			return sender, err
		}
	}
	return s.unmatched(ctx, in, externalUserID), nil
}

// unmatched is a sender no person is matched to, named by the outside system
// when its reader can look names up. A failed lookup leaves the name out.
func (s *LinkService) unmatched(ctx context.Context, in RegisteredIntegration, externalUserID string) ResolvedSender {
	provider, _ := s.providers(in.Provider, in.Namespace, in.EndpointPins)
	reader, ok := provider.Reader.(integrations.NameReader)
	if !ok {
		return unresolved
	}
	botToken, err := s.integrations.BotToken(in)
	if err != nil {
		return unresolved
	}
	name, err := reader.DisplayName(ctx, in.AccountLinking.APIURL, botToken, in.AccountLinking.ExternalAccount, externalUserID)
	if err != nil {
		s.logger.Warn(ctx, "could not read the sender's name",
			logging.Field{Key: "integration", Value: in.Name},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return unresolved
	}
	return ResolvedSender{Method: linkStateNone, ExternalName: displayName(name)}
}

// matchByEmail reads the sender's confirmed email from the outside system and
// stores a match with the one tenant member who has it. asked is false when
// the outside system reports no emails. Otherwise the result is final: the
// lookup also named an unmatched sender.
func (s *LinkService) matchByEmail(ctx context.Context, in RegisteredIntegration, externalUserID string) (sender ResolvedSender, asked bool, err error) {
	provider, _ := s.providers(in.Provider, in.Namespace, in.EndpointPins)
	matcher, ok := provider.Reader.(integrations.EmailMatcher)
	if !ok {
		return unresolved, false, nil
	}
	botToken, err := s.integrations.BotToken(in)
	if err != nil {
		return ResolvedSender{}, true, err
	}
	email, name, ok, err := matcher.VerifiedEmail(ctx, in.AccountLinking.APIURL, botToken, in.AccountLinking.ExternalAccount, externalUserID)
	if err != nil {
		return ResolvedSender{}, true, fmt.Errorf("%w: %w", ErrSenderLookupFailed, err)
	}
	none := ResolvedSender{Method: linkStateNone, ExternalName: displayName(name)}
	if !ok {
		return none, true, nil
	}
	row, memberName, matched, err := s.links.MatchByEmail(ctx, IntegrationLink{
		TenantID: in.TenantID, Integration: in.Name, IntegrationUID: in.UID, Provider: in.Provider,
		ExternalUserID: externalUserID, ExternalDisplayName: displayName(name),
	}, email)
	if err != nil {
		return ResolvedSender{}, true, err
	}
	if !matched {
		// Another event from the sender may have stored the match first.
		row, memberName, err = s.links.ByExternalID(ctx, in.TenantID, in.ref(), externalUserID)
		switch {
		case errors.Is(err, ErrLinkNotFound):
			return none, true, nil
		case err != nil:
			return ResolvedSender{}, true, err
		case !inUse(in, row):
			return none, true, nil
		}
	}
	return matchedSender(row, memberName), true, nil
}

// matchedSender is the person a link or an email match names. A profile name
// that is resolveDisplayName's subject fallback is left out. Only a link
// carries roles: a check button acts as the person and needs a link.
func matchedSender(row IntegrationLink, name string) ResolvedSender {
	sender := ResolvedSender{
		UserID: row.UserID, DisplayName: identityclient.ShownPersonName(name, row.UserID),
		Method: row.Method, ExternalName: row.ExternalDisplayName,
	}
	if row.Method == LinkMethodLink {
		sender.Roles, sender.Member = row.Roles, row.Member
	}
	return sender
}

// displayName bounds the account name an outside system reports.
func displayName(name string) string {
	const maxRunes = 256
	if runes := []rune(name); len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return name
}

// Sweep removes the tenant's links whose integration is not in keep. The
// operator calls it with the integrations that exist.
func (s *LinkService) Sweep(ctx context.Context, tenantID string, keep []IntegrationRef) (int, error) {
	return s.links.Sweep(ctx, tenantID, keep)
}
