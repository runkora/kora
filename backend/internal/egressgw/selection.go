package egressgw

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/credentials"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// ownerScoped is a connector bound to one upstream account. Connectors that
// implement it can be told apart when several connections serve one host.
type ownerScoped interface {
	Owner() string
	RequestOwners(req *http.Request) credentials.RequestOwners
	NodeRepositories(ctx context.Context, ids, categories, repos []string) (map[string]string, bool, error)
	Repositories(ctx context.Context, ids, categories, repos []string) (map[string]string, bool, error)
}

// idLookup resolves one kind of id, node or repository, to "owner/name". The
// bool reports whether an absent id is known to be unseen.
type idLookup struct {
	kind    string
	subject string
	idsAttr attribute.Key
	failure error
	resolve func(s ownerScoped, ctx context.Context, ids, categories, repos []string) (map[string]string, bool, error)
}

var (
	nodeLookup = idLookup{kind: "node", idsAttr: observability.EgressNodeIDCountKey, subject: "node ids", failure: errSpanNodeOwnerLookup, resolve: ownerScoped.NodeRepositories}
	repoLookup = idLookup{kind: "repository", idsAttr: observability.EgressRepositoryIDCountKey, subject: "repository ids", failure: errSpanRepositoryOwnerLookup, resolve: ownerScoped.Repositories}
)

// idsToResolve returns the ids the request names for an owner lookup, node ids
// before repository ids.
func idsToResolve(target credentials.RequestOwners) ([]string, idLookup) {
	if len(target.NodeIDs) > 0 {
		return target.NodeIDs, nodeLookup
	}
	return target.RepoIDs, repoLookup
}

// MaxNodeIDs is the most node ids a document may name for the lookup to select a
// connection. It matches the most ids one lookup call resolves.
const MaxNodeIDs = 100

// selectConnection chooses among the connections serving one host: by the
// owners the request names, else by the one candidate the caller holds, else by
// the owners its node ids resolve to. A request it cannot resolve returns an
// unresolved-connection Denial. See
// docs/adr/2026-10-15-same-host-connection-selection.md.
func (b *Broker) selectConnection(ctx context.Context, claims *token.PlatformClaims, req EgressRequest, candidates []*credentials.Connection) (*credentials.Connection, error) {
	owners := make([]string, len(candidates))
	scoped := map[*credentials.Connection]ownerScoped{}
	var target credentials.RequestOwners
	for i, c := range candidates {
		s, ok := b.openOwnerScoped(c)
		if !ok {
			continue
		}
		scoped[c], owners[i] = s, s.Owner()
		if target.Subject == "" {
			target = s.RequestOwners(req.HTTPRequest)
		}
	}
	if target.Subject == "" {
		target.Subject = "request path"
	}

	var unserved string
	if len(target.Owners) > 0 {
		conn, name, err := selectByOwners(req.Host, candidates, owners, target.Owners, target.Subject)
		if name == "" {
			return conn, err
		}
		unserved = name
	}

	held, scopes, err := b.heldCandidates(ctx, claims, candidates)
	if err != nil {
		b.logger.Error(ctx, "reading caller scopes failed",
			logging.Field{Key: "host", Value: req.Host},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil, &Denial{Reason: DenialPolicyUnavailable, Host: req.Host, cause: err}
	}
	ids, lookup := idsToResolve(target)
	switch {
	case len(held) == 1:
		// The held token reaches only public data of an owner it does not serve.
		return held[0], nil
	case unserved != "":
		return nil, unresolved(req.Host, candidates, false, fmt.Sprintf("owner %s from the %s is served by no connection", unserved, target.Subject))
	case len(held) > 1 && len(ids) > MaxNodeIDs:
		return nil, unresolved(req.Host, candidates, true, fmt.Sprintf("the %s names more than %d %s", target.Subject, MaxNodeIDs, lookup.subject))
	case len(held) > 1 && len(ids) > 0:
		conn, err := b.selectByIDs(ctx, claims, req.Host, candidates, held, scoped, scopes, target, ids, lookup)
		return conn, releaseAssetUnambiguous(req.Host, err)
	}
	return ownerlessConnection(req.Host, candidates, held, scopes, target.Subject)
}

// ownerlessConnection resolves a request that names no owner and that no held
// connection or id lookup settled. The Actions log host is credentialed, so it
// selects the one connection holding an unqualified ci grant. A signed
// release-asset URL carries its own authorization, so it is unresolved but not
// ambiguous, and only the anonymous read fallback serves it.
func ownerlessConnection(host string, candidates, held []*credentials.Connection, scopes []string, subject string) (*credentials.Connection, error) {
	if len(held) > 1 && isActionsResultsHost(host) {
		if conn, err := selectActionsLogConnection(host, candidates, held, scopes); conn != nil || err != nil {
			return conn, err
		}
	}
	return nil, unresolved(host, candidates, len(held) > 1 && !isReleaseAssetHost(host), "the "+subject+" names no owner")
}

// releaseAssetHost serves the signed redirect target of a GitHub release download.
const releaseAssetHost = "release-assets.githubusercontent.com"

// actionsResultsHost serves the Actions log Twirp API. It is credentialed and
// names no repository.
const actionsResultsHost = "results-receiver.actions.githubusercontent.com"

// categoryCI is the GitHub ci category, as the githubapp adapter names it.
const categoryCI = "ci"

func isActionsResultsHost(host string) bool {
	return strings.EqualFold(strings.TrimSuffix(host, "."), actionsResultsHost)
}

// selectActionsLogConnection narrows the held candidates for the Actions log
// host to those with an unqualified ci grant. The host is credentialed (ci:read
// Twirp POSTs) and names no repository, so only such a grant can satisfy it. It
// returns the one holder, an ambiguous denial for several, or neither for none.
func selectActionsLogConnection(host string, candidates, held []*credentials.Connection, scopes []string) (*credentials.Connection, error) {
	withCI := slices.DeleteFunc(slices.Clone(held), func(c *credentials.Connection) bool {
		g := grantsOn(scopes, c.Name)
		return !g.unqualified[categoryCI] && !g.unqualified[parentCategory]
	})
	switch {
	case len(withCI) == 1:
		return withCI[0], nil
	case len(withCI) > 1:
		return nil, unresolved(host, candidates, true, "the Actions log host names no repository and the caller holds a ci grant on more than one connection serving it; narrow the grant to one connection")
	}
	return nil, nil
}

// releaseAssetUnambiguous keeps a release asset whose repository id selects no
// connection unambiguous, so the anonymous read fallback can still serve it.
func releaseAssetUnambiguous(host string, err error) error {
	var d *Denial
	if errors.As(err, &d) && isReleaseAssetHost(host) {
		d.ambiguous = false
	}
	return err
}

func isReleaseAssetHost(host string) bool {
	return strings.EqualFold(strings.TrimSuffix(host, "."), releaseAssetHost)
}

// selectByOwners returns the one candidate every named owner maps to, or the
// first named owner no candidate serves. Owners that span candidates deny the
// request, since one request carries one token.
func selectByOwners(host string, candidates []*credentials.Connection, owners, named []string, subject string) (*credentials.Connection, string, error) {
	var selected *credentials.Connection
	for _, name := range named {
		i := slices.Index(owners, name)
		if i < 0 {
			return nil, name, nil
		}
		if selected != nil && selected != candidates[i] {
			return nil, "", unresolved(host, candidates, true, fmt.Sprintf("owners %s from the %s are served by different connections", strings.Join(named, ", "), subject))
		}
		selected = candidates[i]
	}
	return selected, "", nil
}

// selectByIDs selects among the held candidates by the owners the request's
// node or repository ids resolve to. Its denials never name a resolved owner, to
// keep objects outside the caller's connections from leaking through them.
func (b *Broker) selectByIDs(ctx context.Context, claims *token.PlatformClaims, host string, candidates, held []*credentials.Connection, scoped map[*credentials.Connection]ownerScoped, scopes []string, target credentials.RequestOwners, ids []string, lookup idLookup) (*credentials.Connection, error) {
	resolved, err := b.resolveOwners(ctx, claims, host, held, scoped, scopes, ids, lookup)
	if err != nil {
		return nil, unresolved(host, candidates, true, "the "+lookup.kind+" id lookup failed")
	}
	if len(resolved) == 0 {
		return nil, unresolved(host, candidates, true, "the "+target.Subject+" names no owner, and none of its "+lookup.subject+" resolved to one")
	}
	var selected *credentials.Connection
	for _, owner := range resolved {
		i := slices.IndexFunc(held, func(c *credentials.Connection) bool { return scoped[c] != nil && scoped[c].Owner() == owner })
		if i < 0 {
			return nil, unresolved(host, candidates, true, "the "+lookup.subject+" in the "+target.Subject+" resolve to an account none of the agent's connections serves")
		}
		if selected != nil && selected != held[i] {
			return nil, unresolved(host, candidates, true, "the "+lookup.subject+" in the "+target.Subject+" resolve to accounts served by different connections")
		}
		selected = held[i]
	}
	return selected, nil
}

// resolveOwners returns the distinct owners of the ids that resolve,
// trying each held candidate in turn for the ids still unresolved. A lookup sees
// only the categories the caller holds unqualified on that connection, and a
// cached owner counts only for the same connection and categories. Ids no held
// candidate can see are ignored.
func (b *Broker) resolveOwners(ctx context.Context, claims *token.PlatformClaims, host string, held []*credentials.Connection, scoped map[*credentials.Connection]ownerScoped, scopes, ids []string, lookup idLookup) ([]string, error) {
	found := map[string]bool{}
	pending := slices.Clone(ids)
	for _, c := range held {
		s, ok := scoped[c]
		categories := grantsOn(scopes, c.Name).selectionCategories()
		if len(pending) == 0 || !ok || len(categories) == 0 {
			continue
		}
		resolved, err := b.resolveRepositories(ctx, claims, host, c, s, pending, categories, nil, lookup)
		if err != nil {
			return nil, err
		}
		// Only an "owner/name" value has an owner; an object type such as "User" has none.
		pending = slices.DeleteFunc(pending, func(id string) bool {
			owner, _, ok := strings.Cut(resolved[id], "/")
			if ok && owner != "" {
				found[owner] = true
			}
			return ok && owner != ""
		})
	}
	return slices.Sorted(maps.Keys(found)), nil
}

// resolveRepositories resolves ids to "owner/name" with one connection's lookup
// token for categories, limited to repos when repos is not nil, through the
// cache. A cached entry counts only for the same connection, categories and
// repositories. Ids the token cannot see are absent.
func (b *Broker) resolveRepositories(ctx context.Context, claims *token.PlatformClaims, host string, c *credentials.Connection, s ownerScoped, ids, categories, repos []string, lookup idLookup) (map[string]string, error) {
	tenantID := claims.Kora.TenantID
	// Quoting each category and repository keeps a comma in a qualifier from
	// colliding with a list of two.
	cacheConn := fmt.Sprintf("%s|%s|%q|%q", lookup.kind, c.Name, categories, repos)
	resolved := map[string]string{}
	var misses []string
	for _, id := range ids {
		repo, hit := b.nodeOwners.get(tenantID, host, cacheConn, id)
		switch {
		case !hit:
			misses = append(misses, id)
		case repo != "":
			resolved[id] = repo
		}
	}
	if len(misses) == 0 {
		return resolved, nil
	}
	looked, complete, err := b.lookupOwners(ctx, claims, c, s, misses, categories, repos, lookup)
	if err != nil {
		return nil, err
	}
	// An id this token cannot see is cached as "" to spare repeat lookups, but
	// only when the response carried no errors that could explain its absence.
	for _, id := range misses {
		if looked[id] != "" {
			resolved[id] = looked[id]
		}
		if looked[id] != "" || complete {
			b.nodeOwners.put(tenantID, host, cacheConn, id, looked[id])
		}
	}
	return resolved, nil
}

// lookupOwners runs one candidate's id lookup under its own span and
// logs it with the run attribution. Its result never reaches the agent.
func (b *Broker) lookupOwners(ctx context.Context, claims *token.PlatformClaims, c *credentials.Connection, s ownerScoped, ids, categories, repos []string, lookup idLookup) (map[string]string, bool, error) {
	ctx, span := tracer.Start(ctx, "egressgw.Broker.lookupOwners", trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	span.SetAttributes(observability.ConnectionNameKey.String(c.Name), lookup.idsAttr.Int(len(ids)))

	resolved, complete, err := lookup.resolve(s, ctx, ids, categories, repos)
	fields := []logging.Field{
		{Key: "connection", Value: c.Name},
		{Key: lookup.kind + "_ids", Value: len(ids)},
		{Key: "resolved", Value: len(resolved)},
		{Key: "complete", Value: complete},
		{Key: "tenant_id", Value: claims.Kora.TenantID},
		{Key: "principal_id", Value: claims.Subject},
		{Key: "run_id", Value: claims.Kora.Claims["run_id"]},
	}
	if err != nil {
		observability.RecordFailure(span, err, lookup.failure)
		b.logger.Warn(ctx, lookup.kind+" id owner lookup failed", append(fields, logging.Field{Key: "error", Value: err.Error()})...)
		return nil, false, err
	}
	b.logger.Info(ctx, lookup.kind+" id owner lookup", fields...)
	return resolved, complete, nil
}

// openOwnerScoped opens c and returns its connector when it reports owners. A
// connection that fails to open is skipped here and fails if selected.
func (b *Broker) openOwnerScoped(c *credentials.Connection) (ownerScoped, bool) {
	adapter, ok := b.adapters.Lookup(c.Adapter)
	if !ok {
		return nil, false
	}
	connector, err := adapter.Open(*c)
	if err != nil {
		return nil, false
	}
	scoped, ok := connector.(ownerScoped)
	return scoped, ok
}

// heldCandidates returns the candidates the caller holds any scope on. A
// two-part connection:<verb> scope covers every connection, so it holds them all.
func (b *Broker) heldCandidates(ctx context.Context, claims *token.PlatformClaims, candidates []*credentials.Connection) ([]*credentials.Connection, []string, error) {
	scopes, err := b.policy.Scopes(ctx, policy.ScopesInput{Claims: claims})
	if err != nil {
		return nil, nil, fmt.Errorf("read caller scopes: %w", err)
	}
	for _, s := range scopes {
		if parts := strings.Split(s, ":"); len(parts) == 2 && parts[0] == resourceType {
			return candidates, scopes, nil
		}
	}
	var held []*credentials.Connection
	for _, c := range candidates {
		prefix := resourceType + ":" + c.Name + ":"
		for _, s := range scopes {
			if strings.HasPrefix(s, prefix) {
				held = append(held, c)
				break
			}
		}
	}
	return held, scopes, nil
}

// parentCategory stands for a scope that names no category, which holds every
// category on its connection.
const parentCategory = ""

// connectionGrants is what a caller's scopes hold on one connection: the
// categories held without a repository qualifier, the categories held for
// named repositories, and those repositories. A connection:<verb> or
// connection:<name>:<verb> scope holds every category, as parentCategory.
type connectionGrants struct {
	unqualified, qualified, repos map[string]bool
}

func grantsOn(scopes []string, connection string) connectionGrants {
	g := connectionGrants{unqualified: map[string]bool{}, qualified: map[string]bool{}, repos: map[string]bool{}}
	for _, s := range scopes {
		parts := strings.Split(s, ":")
		switch {
		case parts[0] != resourceType:
		case len(parts) == 2, len(parts) == 3 && parts[1] == connection:
			g.unqualified[parentCategory] = true
		case len(parts) == 4 && parts[1] == connection:
			g.unqualified[parts[2]] = true
		case len(parts) == 5 && parts[1] == connection:
			g.qualified[parts[2]], g.repos[strings.ToLower(parts[3])] = true, true
		}
	}
	return g
}

// selectionCategories are the categories a selection lookup may read: only
// those held without a repository qualifier, over the whole installation.
func (g connectionGrants) selectionCategories() []string {
	return slices.Sorted(maps.Keys(g.unqualified))
}

// qualifyingLookup returns the categories and repositories a classification
// lookup may read: every held category, over the whole installation when any
// grant is unqualified, else over the granted repositories only.
func (g connectionGrants) qualifyingLookup() ([]string, []string) {
	categories := maps.Clone(g.unqualified)
	maps.Copy(categories, g.qualified)
	if len(g.unqualified) > 0 {
		return slices.Sorted(maps.Keys(categories)), nil
	}
	return slices.Sorted(maps.Keys(categories)), slices.Sorted(maps.Keys(g.repos))
}

// unresolved builds the denial for a request no single candidate serves. part
// states what could not be tied to an owner.
func unresolved(host string, candidates []*credentials.Connection, ambiguous bool, part string) *Denial {
	names := make([]string, len(candidates))
	for i, c := range candidates {
		names[i] = c.Name
	}
	return &Denial{Reason: DenialConnectionUnresolved, Host: host, Candidates: names, Unresolved: part, ambiguous: ambiguous, adapter: candidates[0].Adapter}
}

// unresolvedConnection handles a request selectConnection could not resolve. No
// credential is minted. An ambiguous request or a failed scope read is denied.
// Any other is served by the anonymous read fallback when it qualifies.
func (b *Broker) unresolvedConnection(ctx context.Context, span trace.Span, claims *token.PlatformClaims, req EgressRequest, d *Denial) (Decision, error) {
	if d.ambiguous || d.Reason != DenialConnectionUnresolved {
		observability.RecordFailure(span, d, ErrForbidden)
		b.logDenial(ctx, claims, req, d)
		return Decision{}, d
	}
	conn := &credentials.Connection{
		TenantID: claims.Kora.TenantID,
		Name:     passthroughConnectionName,
		Adapter:  d.adapter,
		BaseHost: req.Host,
	}
	return b.anonymousReadOrDeny(ctx, span, claims, conn, req, d)
}
