package policy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/bundle"
	"github.com/open-policy-agent/opa/v1/metrics"
	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/open-policy-agent/opa/v1/storage"
	"github.com/open-policy-agent/opa/v1/storage/inmem"
	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
	"golang.org/x/sync/singleflight"
)

// ErrBundleUnexpectedStatus is returned when the bundle endpoint responds
// with a non-200 status code.
var ErrBundleUnexpectedStatus = errors.New("bundle endpoint returned unexpected status")

// errBundleRefresh is the static span status for a periodic refresh that failed.
var errBundleRefresh = errors.New("bundle refresh failed")

// errBundleLoadPanic wraps a panic while loading a bundle, which fails the load instead of the process.
var errBundleLoadPanic = errors.New("bundle load panicked")

const loadBundleSpan = "policy.engine.refresh"

const decisionQuery = "x := {\"allow\": data.kora.authz.allow, \"reason\": data.kora.authz.reason}"
const scopesQuery = "x := data.kora.authz.principal_all_scopes"
const grantDetailQuery = "x := data.kora.authz.principal_grant_detail"
const roleDetailQuery = "x := data.kora.authz.principal_role_detail"
const budgetQuery = "x := {\"allow\": data.kora.budget.budget_allow, \"spend_limit_reached\": data.kora.budget.spend_limit_reached, \"has_limit\": data.kora.budget.has_limit, \"ceilings\": data.kora.budget.ceilings}"
const budgetCategoriesQuery = "x := data.budgets[input.budget_key].categories"
const roleBudgetsQuery = "x := data.role_budgets.role_budgets"
const allBudgetsQuery = "x := data.budgets"
const tenantBudgetQuery = "x := data.tenant_budget.tenant_budget"

// preparedQuery is the subset of rego.PreparedEvalQuery the authz decision path
// calls.
type preparedQuery interface {
	Eval(ctx context.Context, options ...rego.EvalOption) (rego.ResultSet, error)
}

// tenantBundle holds compiled PreparedEvalQueries for a single tenant.
type tenantBundle struct {
	query             preparedQuery
	scopesQuery       rego.PreparedEvalQuery
	requirements      ScopeRequirements
	requirementsErr   error
	grantDetailQuery  rego.PreparedEvalQuery
	roleDetailQuery   rego.PreparedEvalQuery
	budgetQuery       rego.PreparedEvalQuery
	categoriesQuery   rego.PreparedEvalQuery
	roleBudgetsQuery  rego.PreparedEvalQuery
	allBudgetsQuery   rego.PreparedEvalQuery
	tenantBudgetQuery rego.PreparedEvalQuery
	loadedAt          time.Time
	revision          string
	digest            [sha256.Size]byte
	// denied is the grants document's denied flag: the tenant has failed closed.
	denied bool
}

// engine manages per-tenant OPA bundle loading and policy evaluation.
// It polls the Policy Service bundle endpoint for each active tenant and
// caches a PreparedEvalQuery per tenant. All evaluation is in-process.
type engine struct {
	*httpclient.Base
	mu      sync.RWMutex
	bundles map[string]*tenantBundle // tenant_id → compiled bundle
	// loads joins concurrent loads of one tenant. A cold start compiles each tenant once.
	loads          singleflight.Group
	bundleEndpoint string
	pollInterval   time.Duration

	// syncMu guards forced, the per-tenant state of forced fetches.
	syncMu sync.Mutex
	forced map[string]*forcedRefresh // tenant_id → latest forced fetch
	// applied is the start time of the fetch whose result each tenant holds, so
	// a slow older fetch cannot overwrite a newer one. Guarded by mu.
	applied map[string]time.Time

	// forceInterval is the least time between forced fetches for a tenant.
	forceInterval time.Duration
	// now and sleep are the clock; tests replace them.
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// defaultForceInterval is the default least time between forced fetches for a tenant.
const defaultForceInterval = time.Second

// forcedRefresh is one forced fetch. Callers wait on done and read err.
type forcedRefresh struct {
	done    chan struct{}
	err     error
	started time.Time
}

func newEngine(bundleEndpoint string, pollInterval time.Duration, logger logging.Logger) *engine {
	return &engine{
		Base:           httpclient.New("github.com/runkora/kora/backend/internal/platform/policy", logger, 10*time.Second),
		bundles:        make(map[string]*tenantBundle),
		bundleEndpoint: bundleEndpoint,
		pollInterval:   pollInterval,
		applied:        make(map[string]time.Time),
		forceInterval:  defaultForceInterval,
		now:            time.Now,
		sleep:          sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Refresh fetches the tenant's bundle now instead of at the next poll, and
// returns once a fetch that started after the call has finished. A fetch already
// running when Refresh is called may predate the caller's denial, so Refresh
// waits for it and starts another. Concurrent callers share one fetch, and
// fetches for a tenant start at least forceInterval apart. Implements Refresher.
func (e *engine) Refresh(ctx context.Context, tenantID string) error {
	calledAt := e.now()
	for {
		e.syncMu.Lock()
		if e.forced == nil {
			e.forced = make(map[string]*forcedRefresh)
		}
		f := e.forced[tenantID]
		switch {
		case f != nil && !f.started.Before(calledAt):
			// Started after the denial: join it.
			e.syncMu.Unlock()
			return e.awaitForced(ctx, f)
		case f != nil && !isDone(f.done):
			// An older fetch is running. Wait for it, then decide again.
			e.syncMu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		if f != nil {
			if wait := e.forceInterval - e.now().Sub(f.started); wait > 0 {
				e.syncMu.Unlock()
				if err := e.sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
		}
		nf := &forcedRefresh{done: make(chan struct{}), started: e.now()}
		e.forced[tenantID] = nf
		e.syncMu.Unlock()
		go func() {
			// Detached so one caller's cancellation does not fail the others.
			_, nf.err = e.loadBundle(context.WithoutCancel(ctx), tenantID)
			close(nf.done)
		}()
		return e.awaitForced(ctx, nf)
	}
}

func (e *engine) awaitForced(ctx context.Context, f *forcedRefresh) error {
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func isDone(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// Start begins background bundle polling. Implements Evaluator.
func (e *engine) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(e.pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.refreshAll(ctx)
			}
		}
	}()
}

func (e *engine) refreshAll(ctx context.Context) {
	e.mu.RLock()
	tenants := make([]string, 0, len(e.bundles))
	for t := range e.bundles {
		tenants = append(tenants, t)
	}
	e.mu.RUnlock()

	for _, tenantID := range tenants {
		// A load outlives its caller's context, so a shutdown starts no more of them.
		if ctx.Err() != nil {
			return
		}
		e.refresh(ctx, tenantID)
	}
}

// refresh records a summary span only for a changed bundle or a failed poll.
// A poll cut off by shutdown is not a failure.
func (e *engine) refresh(ctx context.Context, tenantID string) {
	start := time.Now()
	changed, err := e.loadOnce(ctx, tenantID, e.loadBundle)
	if (!changed && err == nil) || cutOff(ctx, err) {
		return
	}
	e.SpanSince(ctx, loadBundleSpan, start, err, errBundleRefresh)
	if err != nil {
		e.Logger().Error(ctx, "bundle poll failed",
			logging.Field{Key: "tenant_id", Value: tenantID},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// cutOff reports whether err is the caller's own context ending. A load that
// finished, changed or failed, before shutdown still counts.
func cutOff(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}

// confirmBundle records an unchanged fetch so an older poll cannot overwrite it.
func (e *engine) confirmBundle(tenantID string, cached *tenantBundle, revision string, fetchedAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if fetchedAt.Before(e.applied[tenantID]) {
		return
	}
	e.applied[tenantID] = fetchedAt
	if cached.revision != revision {
		renamed := *cached
		renamed.revision = revision
		cached = &renamed
	}
	e.bundles[tenantID] = cached
}

// loadBundle fetches and compiles a tenant's bundle. It reports whether the
// cached bundle changed: an identical bundle is not recompiled. A poll sends
// the held bundle's ETag, keeps the bundle on a 304, and keeps it under the
// new ETag when a 200 carries the same bytes.
func (e *engine) loadBundle(ctx context.Context, tenantID string) (bool, error) {
	// Overlapping fetches may finish out of order; fetchedAt lets the store
	// step drop a result older than the one already held.
	fetchedAt := e.now()
	e.mu.RLock()
	cached := e.bundles[tenantID]
	e.mu.RUnlock()
	// The loaded bundle's ETag lets policy-service answer an unchanged bundle with 304 and no body.
	header := http.Header{}
	if cached != nil && cached.revision != "" {
		header.Set("If-None-Match", cached.revision)
	}
	_, span, resp, err := e.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: e.bundleEndpoint, Path: "/{tenant_id}", Params: []string{tenantID}, Header: header,
	})
	defer span.End()
	if err != nil {
		return false, fmt.Errorf("fetch bundle for tenant %s: %w", tenantID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		e.mu.Lock()
		if fetchedAt.Before(e.applied[tenantID]) {
			e.mu.Unlock()
			return false, nil
		}
		e.applied[tenantID] = fetchedAt
		delete(e.bundles, tenantID)
		e.mu.Unlock()
		e.Logger().Info(ctx, "bundle evicted for tenant (no grants configured)",
			logging.Field{Key: "tenant_id", Value: tenantID},
		)
		return true, nil
	}

	if resp.StatusCode == http.StatusNotModified && cached != nil {
		e.confirmBundle(tenantID, cached, cached.revision, fetchedAt)
		return false, nil
	}

	if resp.StatusCode != http.StatusOK {
		return false, e.HandleErrorResponse(span, resp, ErrBundleUnexpectedStatus)
	}

	bundleBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, fmt.Errorf("read bundle for tenant %s: %w", tenantID, err)
	}

	revision := resp.Header.Get("ETag")
	if cached != nil && cached.digest == sha256.Sum256(bundleBytes) {
		// The same bundle under a new ETag keeps its compiled queries and sends the new ETag from now on.
		e.confirmBundle(tenantID, cached, revision, fetchedAt)
		return false, nil
	}

	stored, err := e.compileBundle(ctx, tenantID, bundleBytes, revision, fetchedAt)
	if err != nil {
		return false, fmt.Errorf("compile bundle for tenant %s: %w", tenantID, err)
	}

	if !stored {
		return false, nil
	}
	e.Logger().Info(ctx, "bundle loaded",
		logging.Field{Key: "tenant_id", Value: tenantID},
		logging.Field{Key: "revision", Value: revision},
	)
	return true, nil
}

func (e *engine) compileBundle(ctx context.Context, tenantID string, bundleBytes []byte, revision string, fetchedAt time.Time) (bool, error) {
	b, err := bundle.NewReader(bytes.NewReader(bundleBytes)).Read()
	if err != nil {
		return false, fmt.Errorf("parse bundle: %w", err)
	}
	var denied bool
	if grantsDoc, ok := b.Data["grants"].(map[string]any); ok {
		denied, _ = grantsDoc["denied"].(bool)
	}

	tb := &tenantBundle{
		loadedAt: time.Now().UTC(),
		revision: revision,
		digest:   sha256.Sum256(bundleBytes),
		denied:   denied,
	}
	// Keep only the dependency index with the prepared queries. A missing
	// vocabulary blocks grant checks without affecting ordinary lookups.
	tb.requirements, tb.requirementsErr = bundleRequirements(b.Data["vocabulary"])
	var decision rego.PreparedEvalQuery
	err = prepareQueries(ctx, tenantID, &b, []queryTarget{
		{decisionQuery, &decision},
		{scopesQuery, &tb.scopesQuery},
		{grantDetailQuery, &tb.grantDetailQuery},
		{roleDetailQuery, &tb.roleDetailQuery},
		{budgetQuery, &tb.budgetQuery},
		{budgetCategoriesQuery, &tb.categoriesQuery},
		{roleBudgetsQuery, &tb.roleBudgetsQuery},
		{allBudgetsQuery, &tb.allBudgetsQuery},
		{tenantBudgetQuery, &tb.tenantBudgetQuery},
	})
	if err != nil {
		return false, err
	}
	tb.query = decision

	// The new bundle replaces the old one whole, and the old store and compiler are released with it.
	e.mu.Lock()
	defer e.mu.Unlock()
	if fetchedAt.Before(e.applied[tenantID]) {
		return false, nil // a newer fetch already stored its bundle
	}
	e.applied[tenantID] = fetchedAt
	e.bundles[tenantID] = tb
	return true, nil
}

// queryTarget is a query and the field its prepared form goes to.
type queryTarget struct {
	query string
	dst   *rego.PreparedEvalQuery
}

// prepareQueries activates the bundle into a new store and compiler, then
// prepares every query against them. The queries keep no reference to the parsed bundle.
func prepareQueries(ctx context.Context, name string, b *bundle.Bundle, targets []queryTarget) error {
	store := inmem.New()
	compiler := ast.NewCompiler().WithUseTypeCheckAnnotations(true)
	txn, err := store.NewTransaction(ctx, storage.WriteParams)
	if err != nil {
		return fmt.Errorf("open bundle transaction: %w", err)
	}
	err = bundle.Activate(&bundle.ActivateOpts{
		Ctx: ctx, Store: store, Txn: txn, Metrics: metrics.New(),
		Compiler: compiler.WithPathConflictsCheck(storage.NonEmpty(ctx, store, txn)),
		Bundles:  map[string]*bundle.Bundle{name: b},
	})
	if err != nil {
		store.Abort(ctx, txn)
		return fmt.Errorf("activate bundle: %w", err)
	}
	if err = store.Commit(ctx, txn); err != nil {
		return fmt.Errorf("commit bundle: %w", err)
	}
	for _, t := range targets {
		if *t.dst, err = rego.New(rego.Query(t.query), rego.Store(store), rego.Compiler(compiler)).PrepareForEval(ctx); err != nil {
			return fmt.Errorf("prepare query %q: %w", t.query, err)
		}
	}
	return nil
}

// Delegation binding deny reasons. Static sentinels: they surface in span
// status descriptions and structured logs at the enforcement points, so they
// must never carry dynamic content (docs/adr/2026-07-23-delegated-agent-identity.md,
// Decision 4).
const (
	// ReasonDelegationActSubMismatch — the delegation's act.sub is not the
	// platform-token subject: the token was minted for a different agent.
	ReasonDelegationActSubMismatch = "deny:delegation_act_sub_mismatch"
	// ReasonDelegationRunMismatch — the delegation is bound to a different run
	// than the one independently asserted (sandbox platform-token run_id claim,
	// or the stripped /run/{run_id} path prefix). A token lifted from one run
	// is useless anywhere run identity is independently known.
	ReasonDelegationRunMismatch = "deny:delegation_run_mismatch"
	// ReasonDelegationRunUnbound — the delegation carries no run_id claim, so it
	// is bound to no run at all. Every delegation the identity service mints
	// carries one (required at mint; NOT NULL on the issuance row), so an absent
	// claim means a malformed token and is refused rather than waved through.
	ReasonDelegationRunUnbound = "deny:delegation_run_unbound"
)

// checkDelegationBinding rejects a delegation token presented outside the run
// and agent it was minted for. Returns a non-empty deny reason on mismatch.
// Evaluated before any bundle lookup — the denial holds regardless of policy.
func checkDelegationBinding(input CheckInput) string {
	d := input.Delegation
	if d == nil {
		return ""
	}
	if d.ActSub != "" && d.ActSub != input.Claims.Subject {
		return ReasonDelegationActSubMismatch
	}
	// An unbound delegation is refused outright. Returning "" here would have
	// skipped both binding checks below and let a run-less token be presented
	// against any run — the Layer-2 twin of the rego undefined-comparison bypass.
	if d.RunID == "" {
		return ReasonDelegationRunUnbound
	}
	// Sandbox mode: the platform token carries the per-run SVID's run_id claim.
	if tokenRunID := input.Claims.Kora.Claims["run_id"]; tokenRunID != "" && tokenRunID != d.RunID {
		return ReasonDelegationRunMismatch
	}
	// Path mode: the request asserted a /run/{run_id} prefix.
	if input.RunID != "" && input.RunID != d.RunID {
		return ReasonDelegationRunMismatch
	}
	return ""
}

// Check evaluates the allow rule for the given input. Implements Evaluator.
func (e *engine) Check(ctx context.Context, input CheckInput) (Result, error) {
	if input.Claims == nil {
		return Result{Reason: "no claims provided"}, nil
	}
	if reason := checkDelegationBinding(input); reason != "" {
		return Result{Reason: reason}, nil
	}
	tenantID := input.Claims.Kora.TenantID

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil {
		return Result{}, err
	}
	if tb == nil {
		return Result{Reason: "no policy configured for tenant"}, nil
	}

	opaInput := buildOPAInput(input.Claims, input.Delegation, input.ResourceType, input.PathSegments, input.Action, input.Attributes)

	rs, err := tb.query.Eval(ctx, rego.EvalInput(opaInput))
	if err != nil {
		return Result{}, fmt.Errorf("rego eval: %w", err)
	}

	return evalResult(rs), nil
}

// Query filters candidates to those the principal may access. Implements Evaluator.
func (e *engine) Query(ctx context.Context, input QueryInput) ([]string, error) {
	if input.Claims == nil {
		return nil, nil
	}
	tenantID := input.Claims.Kora.TenantID

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if tb == nil {
		return nil, nil
	}

	allowed := make([]string, 0, len(input.Candidates))
	// Candidate.ID never reaches the rego input, so candidates building an
	// identical opaInput always decide identically: evaluations scale with
	// distinct inputs, not candidate count. Keyed on the whole marshaled input
	// so any field buildOPAInput adds is covered without a second edit here.
	decided := make(map[string]bool, len(input.Candidates))
	for _, c := range input.Candidates {
		opaInput := buildOPAInput(input.Claims, input.Delegation, input.ResourceType, c.PathSegments, input.Action, c.Attributes)
		key, err := decisionKey(opaInput)
		if err != nil {
			return nil, fmt.Errorf("decision key for candidate %s: %w", c.ID, err)
		}
		allow, seen := decided[key]
		if !seen {
			rs, evalErr := tb.query.Eval(ctx, rego.EvalInput(opaInput))
			if evalErr != nil {
				return nil, fmt.Errorf("rego eval for candidate %s: %w", c.ID, evalErr)
			}
			allow = evalResult(rs).Allow
			decided[key] = allow
		}
		if allow {
			allowed = append(allowed, c.ID)
		}
	}
	return allowed, nil
}

// decisionKey returns a stable identity for an opaInput. encoding/json sorts map
// keys, so inputs differing only in attribute iteration order share a key.
func decisionKey(in opaInput) (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", fmt.Errorf("marshal opa input: %w", err)
	}
	return string(b), nil
}

// Scopes returns all scopes the principal holds (grants + roles).
// When GrantScopes is set it checks the requirements against the same bundle.
func (e *engine) Scopes(ctx context.Context, input ScopesInput) ([]string, error) {
	if input.Claims == nil {
		return nil, nil
	}
	tenantID := input.Claims.Kora.TenantID

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if tb == nil {
		return nil, nil
	}

	opaInput := principalInput{
		Type:     string(input.Claims.Kora.PrincipalType),
		TenantID: input.Claims.Kora.TenantID,
		ID:       principalID(input.Claims),
		Roles:    extractRoles(input.Claims),
	}

	rs, err := tb.scopesQuery.Eval(ctx, rego.EvalInput(map[string]any{
		"principal": opaInput,
	}))
	if err != nil {
		return nil, fmt.Errorf("rego scopes eval: %w", err)
	}

	held := evalScopesResult(rs)
	if len(input.GrantScopes) > 0 {
		if tb.requirementsErr != nil {
			return nil, tb.requirementsErr
		}
		if err := tb.requirements.checkGrant(held, input.GrantScopes); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// ScopesExplain returns the principal's scopes broken down by source.
// It ignores GrantScopes because it only reports existing access.
func (e *engine) ScopesExplain(ctx context.Context, input ScopesInput) (*ScopesExplainResult, error) {
	if input.Claims == nil {
		return &ScopesExplainResult{}, nil
	}
	tenantID := input.Claims.Kora.TenantID

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if tb == nil {
		return &ScopesExplainResult{}, nil
	}

	opaInput := map[string]any{
		"principal": principalInput{
			Type:     string(input.Claims.Kora.PrincipalType),
			TenantID: input.Claims.Kora.TenantID,
			ID:       principalID(input.Claims),
			Roles:    extractRoles(input.Claims),
		},
	}

	// Query grant details.
	grantRS, err := tb.grantDetailQuery.Eval(ctx, rego.EvalInput(opaInput))
	if err != nil {
		return nil, fmt.Errorf("rego grant detail eval: %w", err)
	}
	fromGrants := evalGrantDetailResult(grantRS)

	// Query role details.
	roleRS, err := tb.roleDetailQuery.Eval(ctx, rego.EvalInput(opaInput))
	if err != nil {
		return nil, fmt.Errorf("rego role detail eval: %w", err)
	}
	fromRoles := evalRoleDetailResult(roleRS)

	// Get effective scopes (flat union).
	scopesRS, err := tb.scopesQuery.Eval(ctx, rego.EvalInput(opaInput))
	if err != nil {
		return nil, fmt.Errorf("rego scopes eval: %w", err)
	}
	effective := evalScopesResult(scopesRS)
	if effective == nil {
		effective = []string{}
	}

	return &ScopesExplainResult{
		FromGrants:      fromGrants,
		FromRoles:       fromRoles,
		EffectiveScopes: effective,
	}, nil
}

// buildBudgetCheckInput assembles the OPA input for the kora.budget module,
// normalising nil maps to empty ones so rego sees JSON objects, never null.
// The delegation block is attached only when a verified delegation is present
// (delegated-agent-identity ADR, Decision 5).
func buildBudgetCheckInput(tenantID string, req BudgetCheckRequest) BudgetCheckInput {
	roles := req.Roles
	if roles == nil {
		roles = []string{}
	}
	spends := req.Spends
	if spends.Principal == nil {
		spends.Principal = map[string]float64{}
	}
	if spends.RolePools == nil {
		spends.RolePools = map[string]float64{}
	}
	if spends.Tenant == nil {
		spends.Tenant = map[string]float64{}
	}
	input := BudgetCheckInput{
		Principal: budgetPrincipal{
			ID:       req.PrincipalID,
			TenantID: tenantID,
			Type:     req.PrincipalType,
			Roles:    roles,
			RunID:    req.RunID,
		},
		Spends: spends,
	}
	if req.DelegatorID != "" {
		input.Delegation = &budgetDelegation{DelegatorID: req.DelegatorID}
		if input.Spends.Delegator == nil {
			input.Spends.Delegator = map[string]float64{}
		}
	}
	return input
}

// CheckBudget evaluates the kora.budget hierarchical ceiling rules.
// Implements Evaluator. Fails open (allow=true, hasLimit=false) when the
// tenant bundle is unavailable or evaluation fails.
func (e *engine) CheckBudget(ctx context.Context, tenantID string, req BudgetCheckRequest) (BudgetResult, error) {
	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil || tb == nil {
		return BudgetResult{Allow: true}, nil // fail open: no bundle available
	}

	input := buildBudgetCheckInput(tenantID, req)

	rs, err := tb.budgetQuery.Eval(ctx, rego.EvalInput(input))
	if err != nil {
		return BudgetResult{Allow: true}, nil // fail open: OPA eval error
	}

	if len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return BudgetResult{Allow: true}, nil // fail open: no result
	}

	decision, ok := rs[0].Bindings["x"].(map[string]any)
	if !ok {
		return BudgetResult{Allow: true}, nil
	}

	allow, _ := decision["allow"].(bool)
	hasLimit, _ := decision["has_limit"].(bool)
	result := BudgetResult{Allow: allow, HasLimit: hasLimit}

	if rawCeilings, ok := decision["ceilings"].([]any); ok {
		for _, raw := range rawCeilings {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			scope, _ := m["scope"].(string)
			id, _ := m["id"].(string)
			window, _ := m["window"].(string)
			result.Ceilings = append(result.Ceilings, BudgetCeiling{
				Scope:    scope,
				ID:       id,
				Window:   window,
				LimitUSD: toFloat(m["limit_usd"]),
				SpendUSD: toFloat(m["spend_usd"]),
			})
		}
	}

	return result, nil
}

// GetTenantBudget returns the tenant rollup cap from the compiled bundle, or
// nil when none is configured. Implements Evaluator. Fails open on any error.
func (e *engine) GetTenantBudget(ctx context.Context, tenantID string) (*TenantBudget, error) {
	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil || tb == nil {
		return nil, nil
	}

	rs, err := tb.tenantBudgetQuery.Eval(ctx)
	if err != nil || len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return nil, nil
	}
	m, ok := rs[0].Bindings["x"].(map[string]any)
	if !ok {
		return nil, nil // null = no cap configured
	}
	cadence, _ := m["reset_cadence"].(string)
	limit := toFloat(m["limit_usd"])
	if limit <= 0 {
		return nil, nil
	}
	return &TenantBudget{LimitUSD: limit, ResetCadence: cadence}, nil
}

// GetBudgetCategories returns the applicable budget categories for the principal
// from data.budgets["TYPE:id"].categories in the compiled bundle.
// Returns nil, nil when the principal has no budget entry (no limit configured).
// Fails open on any error.
func (e *engine) GetBudgetCategories(ctx context.Context, tenantID, principalType, principalID string) ([]BudgetCategory, error) {
	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil || tb == nil {
		return nil, nil
	}

	rs, err := tb.categoriesQuery.Eval(ctx, rego.EvalInput(map[string]any{
		"budget_key": BudgetKey{Type: principalType, ID: principalID}.String(),
	}))
	if err != nil || len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return nil, nil
	}

	raw, ok := rs[0].Bindings["x"]
	if !ok {
		return nil, nil
	}

	rawSlice, ok := raw.([]any)
	if !ok {
		return nil, nil
	}

	cats := make([]BudgetCategory, 0, len(rawSlice))
	for _, v := range rawSlice {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		source, _ := m["source"].(string)
		id, _ := m["id"].(string)
		cadence, _ := m["reset_cadence"].(string)
		if source == "" || id == "" {
			continue
		}
		cats = append(cats, BudgetCategory{
			Source:         source,
			ID:             id,
			ResetCadence:   cadence,
			LimitUSD:       toFloat(m["limit_usd"]),
			PerRunLimitUSD: toFloat(m["per_run_limit_usd"]),
		})
	}
	return cats, nil
}

// GetRoleBudgets returns the budget categories for the given OIDC role names
// from data.role_budgets.role_budgets in the compiled bundle.
// Only roles with a configured budget are included; unknown roles are silently skipped.
// Returns nil, nil when no bundle is available or on any evaluation error (fail open).
func (e *engine) GetRoleBudgets(ctx context.Context, tenantID string, roleNames []string) ([]BudgetCategory, error) {
	if len(roleNames) == 0 {
		return nil, nil
	}

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil || tb == nil {
		return nil, nil
	}

	rs, err := tb.roleBudgetsQuery.Eval(ctx)
	if err != nil || len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return nil, nil
	}

	raw, ok := rs[0].Bindings["x"]
	if !ok {
		return nil, nil
	}

	roleBudgetMap, ok := raw.(map[string]any)
	if !ok {
		return nil, nil
	}

	cats := make([]BudgetCategory, 0, len(roleNames))
	for _, role := range roleNames {
		entry, exists := roleBudgetMap[role]
		if !exists {
			continue
		}
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		cadence, _ := m["reset_cadence"].(string)
		pooled, _ := m["pooled"].(bool)
		cats = append(cats, BudgetCategory{
			Source:       "role",
			ID:           role,
			ResetCadence: cadence,
			LimitUSD:     toFloat(m["limit_usd"]),
			Pooled:       pooled,
		})
	}
	return cats, nil
}

// ListBudgets returns every budget assignment in the tenant's compiled bundle.
// Implements Evaluator. Fails open: returns empty maps when the bundle is
// unavailable or evaluation fails.
func (e *engine) ListBudgets(ctx context.Context, tenantID string) (map[BudgetKey]PrincipalBudget, map[string]RoleBudget, error) {
	principals := make(map[BudgetKey]PrincipalBudget)
	roleBudgets := make(map[string]RoleBudget)

	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil || tb == nil {
		return principals, roleBudgets, nil
	}

	for pid, raw := range evalToMap(ctx, tb.allBudgetsQuery) {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		key, ok := parseBudgetKey(pid)
		if !ok {
			continue
		}
		principals[key] = parsePrincipalBudget(entry)
	}

	for role, raw := range evalToMap(ctx, tb.roleBudgetsQuery) {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		cadence, _ := m["reset_cadence"].(string)
		pooled, _ := m["pooled"].(bool)
		roleBudgets[role] = RoleBudget{
			LimitUSD:     toFloat(m["limit_usd"]),
			ResetCadence: cadence,
			Pooled:       pooled,
		}
	}

	return principals, roleBudgets, nil
}

// evalToMap evaluates a prepared query whose single binding "x" is an object,
// returning nil (fail open) on any evaluation error or shape mismatch.
func evalToMap(ctx context.Context, q rego.PreparedEvalQuery) map[string]any {
	rs, err := q.Eval(ctx)
	if err != nil || len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return nil
	}
	m, _ := rs[0].Bindings["x"].(map[string]any)
	return m
}

// parsePrincipalBudget converts one data.budgets entry into a PrincipalBudget.
func parsePrincipalBudget(entry map[string]any) PrincipalBudget {
	pb := PrincipalBudget{
		EffectiveLimits:         map[string]float64{},
		EffectivePerRunLimitUSD: toFloat(entry["effective_per_run_limit_usd"]),
	}
	if limits, ok := entry["effective_limits"].(map[string]any); ok {
		for w, l := range limits {
			pb.EffectiveLimits[w] = toFloat(l)
		}
	}
	cats, ok := entry["categories"].([]any)
	if !ok {
		return pb
	}
	for _, c := range cats {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		source, _ := m["source"].(string)
		id, _ := m["id"].(string)
		cadence, _ := m["reset_cadence"].(string)
		if source == "" || id == "" {
			continue
		}
		pb.Categories = append(pb.Categories, BudgetCategory{
			Source:         source,
			ID:             id,
			ResetCadence:   cadence,
			LimitUSD:       toFloat(m["limit_usd"]),
			PerRunLimitUSD: toFloat(m["per_run_limit_usd"]),
		})
	}
	return pb
}

// toFloat extracts a float64 from an OPA result value, which arrives as
// either float64 or json.Number depending on the evaluation path.
func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func evalGrantDetailResult(rs rego.ResultSet) []GrantDetail {
	if len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return []GrantDetail{}
	}
	raw, ok := rs[0].Bindings["x"]
	if !ok {
		return []GrantDetail{}
	}
	rawSlice, ok := raw.([]any)
	if !ok {
		return []GrantDetail{}
	}
	details := make([]GrantDetail, 0, len(rawSlice))
	for _, v := range rawSlice {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		grantID, _ := m["grant_id"].(string)
		scopesRaw, _ := m["scopes"].([]any)
		scopes := make([]string, 0, len(scopesRaw))
		for _, s := range scopesRaw {
			if str, ok := s.(string); ok {
				scopes = append(scopes, str)
			}
		}
		details = append(details, GrantDetail{GrantID: grantID, Scopes: scopes})
	}
	return details
}

func evalRoleDetailResult(rs rego.ResultSet) []RoleDetail {
	if len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return []RoleDetail{}
	}
	raw, ok := rs[0].Bindings["x"]
	if !ok {
		return []RoleDetail{}
	}
	rawSlice, ok := raw.([]any)
	if !ok {
		return []RoleDetail{}
	}
	details := make([]RoleDetail, 0, len(rawSlice))
	for _, v := range rawSlice {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		scopesRaw, _ := m["scopes"].([]any)
		scopes := make([]string, 0, len(scopesRaw))
		for _, s := range scopesRaw {
			if str, ok := s.(string); ok {
				scopes = append(scopes, str)
			}
		}
		details = append(details, RoleDetail{Role: role, Scopes: scopes})
	}
	return details
}

func evalScopesResult(rs rego.ResultSet) []string {
	if len(rs) == 0 || len(rs[0].Bindings) == 0 {
		return nil
	}
	raw, ok := rs[0].Bindings["x"]
	if !ok {
		return nil
	}
	// OPA returns sets as []interface{}.
	rawSlice, ok := raw.([]any)
	if !ok {
		return nil
	}
	scopes := make([]string, 0, len(rawSlice))
	for _, v := range rawSlice {
		if s, ok := v.(string); ok {
			scopes = append(scopes, s)
		}
	}
	return scopes
}

// TenantDenied reports whether the tenant's loaded bundle marks it failed closed.
func (e *engine) TenantDenied(ctx context.Context, tenantID string) (bool, error) {
	tb, err := e.bundleForTenant(ctx, tenantID)
	if err != nil {
		return false, err
	}
	return tb != nil && tb.denied, nil
}

func (e *engine) bundleForTenant(ctx context.Context, tenantID string) (*tenantBundle, error) {
	e.mu.RLock()
	tb, ok := e.bundles[tenantID]
	e.mu.RUnlock()
	if ok {
		return tb, nil
	}

	// Lazy load on first request for this tenant.
	if _, err := e.loadOnce(ctx, tenantID, e.loadBundle); err != nil {
		return nil, fmt.Errorf("no bundle loaded for tenant %s: %w", tenantID, err)
	}
	e.mu.RLock()
	tb = e.bundles[tenantID]
	e.mu.RUnlock()
	return tb, nil // nil means no grants configured — caller handles
}

// loadOnce runs load for a tenant once for all callers that ask at the same
// time. Each caller waits until its own context ends, and the load runs on for the others.
// Callers pass loadBundle.
func (e *engine) loadOnce(ctx context.Context, tenantID string, load func(context.Context, string) (bool, error)) (bool, error) {
	done := e.loads.DoChan(tenantID, func() (changed any, err error) {
		// DoChan re-panics a load's panic in a new goroutine, where nothing can recover it.
		defer func() {
			if r := recover(); r != nil {
				e.Logger().Error(ctx, "bundle load panicked",
					logging.Field{Key: "tenant_id", Value: tenantID},
					logging.Field{Key: "panic", Value: fmt.Sprint(r)},
					logging.Field{Key: "stack", Value: string(debug.Stack())},
				)
				err = fmt.Errorf("%w: tenant %s: %v", errBundleLoadPanic, tenantID, r)
			}
		}()
		return load(context.WithoutCancel(ctx), tenantID)
	})
	select {
	case <-ctx.Done():
		return false, fmt.Errorf("wait for bundle of tenant %s: %w", tenantID, ctx.Err())
	case res := <-done:
		if res.Err != nil {
			return false, res.Err
		}
		return res.Val.(bool), nil
	}
}

func evalResult(rs rego.ResultSet) Result {
	if len(rs) == 0 || len(rs[0].Expressions) == 0 {
		return Result{Reason: "deny:no_policy_result"}
	}
	// The query produces: x := {"allow": bool, "reason": string}
	// The binding is in Bindings, not Expressions.
	if len(rs[0].Bindings) > 0 {
		if decision, ok := rs[0].Bindings["x"].(map[string]any); ok {
			allow, _ := decision["allow"].(bool)
			reason, _ := decision["reason"].(string)
			return Result{Allow: allow, Reason: reason}
		}
	}
	return Result{Reason: "deny:no_policy_result"}
}

// opaInput is the JSON structure consumed by authz.rego.
type opaInput struct {
	Principal         principalInput `json:"principal"`
	DelegationPresent bool           `json:"delegation_present"`
	DelegationScopes  []string       `json:"delegation_scopes"`
	DelegatorID       string         `json:"delegator_id,omitempty"`
	// DelegatorPrincipalType is the verified delegation token's
	// delegator_principal_type claim (always HUMAN for v1 tokens). The rego
	// delegator-grant leg matches grants on principal type as well as id, so
	// omitting it fails the leg closed.
	DelegatorPrincipalType string        `json:"delegator_principal_type,omitempty"`
	RequiredScope          string        `json:"required_scope"`
	Resource               resourceInput `json:"resource"`
	Action                 string        `json:"action"`
}

type principalInput struct {
	Type     string   `json:"type"`
	TenantID string   `json:"tenant_id"`
	ID       string   `json:"id"`
	Roles    []string `json:"roles"`
}

type resourceInput struct {
	Type       string            `json:"type"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

func buildOPAInput(
	claims *token.PlatformClaims,
	delegation *DelegationClaims,
	resourceType string,
	pathSegments []string,
	action string,
	attrs map[string]string,
) opaInput {
	requiredScope := DeriveRequiredScope(resourceType, pathSegments, action)

	input := opaInput{
		Principal: principalInput{
			Type:     string(claims.Kora.PrincipalType),
			TenantID: claims.Kora.TenantID,
			ID:       principalID(claims),
			Roles:    extractRoles(claims),
		},
		RequiredScope: requiredScope,
		Resource:      resourceInput{Type: resourceType, Attributes: attrs},
		Action:        action,
	}

	if delegation != nil {
		input.DelegationPresent = true
		// Normalise nil → empty so the rego sees a JSON array, never null: v1
		// delegation tokens carry no scope claim, and an empty/absent scope set
		// means the token-scope leg of the intersection is satisfied and
		// authority is evaluated live (delegated-agent-identity ADR, Decision 3).
		input.DelegationScopes = delegation.Scopes
		if input.DelegationScopes == nil {
			input.DelegationScopes = []string{}
		}
		input.DelegatorID = delegation.Sub
		input.DelegatorPrincipalType = delegation.DelegatorPrincipalType
	}

	return input
}

// principalID returns the correct principal identifier for OPA grant lookups.
// For PAT principals, sub holds the issuing user's OIDC subject for attribution;
// the grant is keyed on the PAT UUID stored in PatID instead.
func principalID(claims *token.PlatformClaims) string {
	if claims.Kora.PrincipalType == token.PrincipalTypePAT && claims.Kora.PatID != "" {
		return claims.Kora.PatID
	}
	return claims.Subject
}

func extractRoles(claims *token.PlatformClaims) []string {
	if claims.Kora.Claims == nil {
		return []string{}
	}
	raw, ok := claims.Kora.Claims["roles"]
	if !ok || raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	roles := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			roles = append(roles, trimmed)
		}
	}
	return roles
}
