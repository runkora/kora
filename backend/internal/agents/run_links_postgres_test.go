package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/events"
)

// linkSource is a source about the object key.
func linkSource(kind RunSourceKind, key string, linkable bool) RunSource {
	return RunSource{
		Kind: RunSourceTrigger, URL: "https://example.com/" + key, Label: key, Provider: RunSourceProviderGitHub,
		Object: &RunObject{Key: key, Kind: kind, Linkable: linkable},
	}
}

// startLinked creates a run with sources and fails the test on any error, the link's included.
func startLinked(t *testing.T, r *PostgresRepository, tenant, agentID string, sources ...RunSource) Run {
	t.Helper()
	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: agentID, CreatedBy: "trigger:t", Sources: sources}
	if _, linkErr, err := r.CreateRun(context.Background(), run); err != nil || linkErr != nil {
		t.Fatalf("CreateRun: %v, link %v", err, linkErr)
	}
	got, err := r.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return *got
}

func reread(t *testing.T, r *PostgresRepository, id string) Run {
	t.Helper()
	got, err := r.GetRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return *got
}

func sourceByKey(run Run, key string) (RunSource, bool) {
	for _, s := range run.Sources {
		if s.Object != nil && s.Object.Key == key {
			return s, true
		}
	}
	return RunSource{}, false
}

// Two runs that name one object share a chain and each other's sources, a finished run included.
func TestPostgres_RunLinkingSharedObject(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-12", true)
	pr := linkSource(RunSourcePullRequest, "github:github.com/o/r#7", true)

	a := startLinked(t, r, tenant, at.ID, jira)
	if a.LinkChainID != "" {
		t.Fatalf("a lone run has chain %s, want none", a.LinkChainID)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET state = 'completed' WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	b := startLinked(t, r, tenant, at.ID, pr, jira)
	a = reread(t, r, a.ID)
	if b.LinkChainID == "" || a.LinkChainID != b.LinkChainID {
		t.Fatalf("chains = %q and %q, want one", a.LinkChainID, b.LinkChainID)
	}
	if s, ok := sourceByKey(a, pr.Object.Key); !ok || s.Origin != RunSourceInherited || s.FromRun != b.ID || s.Kind != RunSourcePullRequest {
		t.Errorf("finished run's inherited pull request = %+v, %v", s, ok)
	}
	if len(b.Sources) != 2 {
		t.Errorf("b sources = %+v, want its own two: the shared issue is not inherited twice", b.Sources)
	}

	envs := runEvents(recorded(t, r, tenant))
	linked := slices.DeleteFunc(slices.Clone(envs), func(e events.Envelope) bool { return e.Type != events.RunLinked })
	if len(linked) != 1 || linked[0].Run != b.ID {
		t.Fatalf("linked events = %v, want one for b", eventTypes(envs))
	}
	var created events.Envelope
	for _, e := range envs {
		if e.Type == events.RunCreated && e.Run == b.ID {
			created = e
		}
	}
	var entity events.RunPayload
	raw, _ := json.Marshal(created.Data.Entity)
	if err := json.Unmarshal(raw, &entity); err != nil {
		t.Fatal(err)
	}
	if entity.LinkChainID != b.LinkChainID || len(entity.Sources) != 2 || entity.Sources[0].ObjectKey != pr.Object.Key || entity.Sources[0].Origin != "direct" {
		t.Errorf("created entity = %+v", entity)
	}
}

// A repository is recorded and never links.
func TestPostgres_RunLinkingNotLinkable(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	repo := linkSource(RunSourceRepository, "github:github.com/o/r", false)
	a := startLinked(t, r, tenant, at.ID, repo)
	b := startLinked(t, r, tenant, at.ID, repo)
	if a.LinkChainID != "" || b.LinkChainID != "" {
		t.Errorf("chains = %q, %q, want none", a.LinkChainID, b.LinkChainID)
	}
	var n int
	if err := r.pool.QueryRow(context.Background(), `SELECT count(*) FROM run_objects WHERE tenant_id = $1 AND object_key = $2 AND NOT linkable`, tenant, repo.Object.Key).Scan(&n); err != nil || n != 2 {
		t.Errorf("run_objects = %d, %v, want 2 rows", n, err)
	}
}

// A run that holds objects of two chains merges them into the older one.
func TestPostgres_RunLinkingMerge(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	x := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-1", true)
	y := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-2", true)
	a := startLinked(t, r, tenant, at.ID, x)
	b := startLinked(t, r, tenant, at.ID, x, linkSource(RunSourceBranch, "github:github.com/o/r@b", true))
	c := startLinked(t, r, tenant, at.ID, y)
	d := startLinked(t, r, tenant, at.ID, y)
	older, younger := reread(t, r, a.ID).LinkChainID, reread(t, r, c.ID).LinkChainID
	if older == "" || younger == "" || older == younger {
		t.Fatalf("chains before the merge = %q, %q", older, younger)
	}
	e := startLinked(t, r, tenant, at.ID, x, y)
	for _, id := range []string{a.ID, b.ID, c.ID, d.ID, e.ID} {
		if got := reread(t, r, id).LinkChainID; got != older {
			t.Errorf("run %s chain = %s, want %s", id, got, older)
		}
	}
	var mergedInto string
	if err := r.pool.QueryRow(ctx, `SELECT merged_into::text FROM run_link_chains WHERE id = $1`, younger).Scan(&mergedInto); err != nil || mergedInto != older {
		t.Errorf("merged_into = %q, %v, want %s", mergedInto, err, older)
	}
	if s, ok := sourceByKey(reread(t, r, d.ID), "github:github.com/o/r@b"); !ok || s.FromRun != b.ID {
		t.Errorf("d's branch from b = %+v, %v", s, ok)
	}
}

// A run's own source replaces the inherited copy of the same object in place.
func TestPostgres_RunLinkingOriginPrecedence(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-12", true)
	pr := linkSource(RunSourcePullRequest, "github:github.com/o/r#7", true)
	startLinked(t, r, tenant, at.ID, jira, pr)
	b := startLinked(t, r, tenant, at.ID, jira)
	if s, _ := sourceByKey(b, pr.Object.Key); s.Origin != RunSourceInherited {
		t.Fatalf("b's pull request = %+v, want inherited", s)
	}
	own := pr
	own.Label = "PR #7 own"
	if linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: b.ID, TenantID: tenant, Content: "join", Sources: []RunSource{own}}); err != nil || linkErr != nil {
		t.Fatalf("AppendRunMessage: %v, link %v", err, linkErr)
	}
	got := reread(t, r, b.ID)
	if s, _ := sourceByKey(got, pr.Object.Key); s.Origin != "" || s.FromRun != "" || s.Label != "PR #7 own" || got.Sources[1].Label != "PR #7 own" {
		t.Errorf("b's sources = %+v, want its own pull request in the inherited one's place", got.Sources)
	}
}

// Inherited sources fill a run to 40 of 50. Objects past the cap still link.
func TestPostgres_RunLinkingCap(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	shared := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-1", true)
	plain := func(prefix string, n int) []RunSource {
		out := make([]RunSource, n)
		for i := range out {
			out[i] = RunSource{Kind: RunSourceLink, URL: fmt.Sprintf("https://example.com/%s/%d", prefix, i), Label: "x"}
		}
		return out
	}
	a := startLinked(t, r, tenant, at.ID, append([]RunSource{shared}, plain("a", 34)...)...)
	b := startLinked(t, r, tenant, at.ID, append([]RunSource{shared}, plain("b", 19)...)...)
	if n := len(reread(t, r, a.ID).Sources); n != maxInheritedFill {
		t.Errorf("a sources = %d, want %d", n, maxInheritedFill)
	}
	if n := len(reread(t, r, b.ID).Sources); n != maxInheritedFill {
		t.Errorf("b sources = %d, want %d", n, maxInheritedFill)
	}
	for i := range 2 {
		join := plain(fmt.Sprintf("late%d", i), 9)
		join = append(join, linkSource(RunSourceBranch, fmt.Sprintf("github:github.com/o/r@late%d", i), true))
		if linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: a.ID, TenantID: tenant, Content: "join", Sources: join}); err != nil || linkErr != nil {
			t.Fatalf("AppendRunMessage: %v, link %v", err, linkErr)
		}
	}
	if n := len(reread(t, r, a.ID).Sources); n != maxRunSourcesPerRun {
		t.Errorf("a sources after joins = %d, want %d", n, maxRunSourcesPerRun)
	}
	// late1's branch fell past a's cap. Its object still links a third run into the chain.
	c := startLinked(t, r, tenant, at.ID, linkSource(RunSourceBranch, "github:github.com/o/r@late1", true))
	if c.LinkChainID != reread(t, r, a.ID).LinkChainID {
		t.Errorf("c chain = %q, want a's", c.LinkChainID)
	}
}

// The same object in another tenant links nothing.
func TestPostgres_RunLinkingTenantIsolation(t *testing.T) {
	r, tenant := testRunRepo(t)
	other, otherTenant := testRunRepo(t)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-12", true)
	a := startLinked(t, r, tenant, seedRunAgentType(t, r, tenant, IdentityModeAutonomous).ID, jira)
	b := startLinked(t, other, otherTenant, seedRunAgentType(t, other, otherTenant, IdentityModeAutonomous).ID, jira)
	if a.LinkChainID != "" || b.LinkChainID != "" || len(b.Sources) != 1 {
		t.Errorf("runs across tenants linked: %q %q %+v", a.LinkChainID, b.LinkChainID, b.Sources)
	}
}

// Concurrent starts that name one object end in one chain.
func TestPostgres_RunLinkingConcurrent(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	key := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-9", true)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			own := []RunSource{key, {Kind: RunSourceLink, URL: fmt.Sprintf("https://example.com/%d", i), Label: "x"}}
			run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "trigger:t", Sources: own}
			_, linkErr, err := r.CreateRun(ctx, run)
			if err == nil {
				err = linkErr
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := r.pool.Query(ctx, `SELECT COALESCE(link_chain_id::text, ''), jsonb_array_length(sources) FROM runs WHERE tenant_id = $1`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		chain string
		n     int
	}
	got, err := pgx.CollectRows(rows, func(cr pgx.CollectableRow) (row, error) {
		var out row
		return out, cr.Scan(&out.chain, &out.n)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if g.chain == "" || g.chain != got[0].chain || g.n != 9 {
			t.Errorf("runs = %+v, want one chain and 9 sources each", got)
			break
		}
	}
}

// A failed link rolls back the link alone. The join keeps its message and its own sources.
func TestPostgres_RunLinkingFailureKeepsTheJoin(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-3", true)
	a := startLinked(t, r, tenant, at.ID, jira)
	b := startLinked(t, r, tenant, at.ID, jira)
	// b's stored sources cannot be decoded, so propagating to it fails.
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET sources = '{}' WHERE id = $1`, b.ID); err != nil {
		t.Fatal(err)
	}
	pr := linkSource(RunSourcePullRequest, "github:github.com/o/r#3", true)
	linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: a.ID, TenantID: tenant, Content: "join", Sources: []RunSource{pr}})
	if err != nil || linkErr == nil {
		t.Fatalf("AppendRunMessage = %v, link %v, want the message stored and the link failed", err, linkErr)
	}
	if _, ok := sourceByKey(reread(t, r, a.ID), pr.Object.Key); !ok {
		t.Error("the join's own source was rolled back with the link")
	}
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM run_messages WHERE run_id = $1`, a.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("messages = %d, %v, want 1", n, err)
	}
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM run_objects WHERE run_id = $1 AND object_key = $2`, a.ID, pr.Object.Key).Scan(&n); err != nil || n != 1 {
		t.Errorf("objects = %d, %v, want the pull request recorded", n, err)
	}
}

// A run an event trigger starts joins the chain of the run that emitted the event, a lone run included.
func TestPostgres_RunLinkingEmittingRun(t *testing.T) {
	r, tenant := testRunRepo(t)
	other, otherTenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-5", true)
	emitter := startLinked(t, r, tenant, at.ID, jira)

	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "trigger:t", LinkRunID: emitter.ID}
	if _, linkErr, err := r.CreateRun(ctx, run); err != nil || linkErr != nil {
		t.Fatalf("CreateRun: %v, link %v", err, linkErr)
	}
	got := reread(t, r, run.ID)
	if got.LinkChainID == "" || got.LinkChainID != reread(t, r, emitter.ID).LinkChainID {
		t.Fatalf("chains = %q and %q, want one", got.LinkChainID, reread(t, r, emitter.ID).LinkChainID)
	}
	if s, ok := sourceByKey(got, jira.Object.Key); !ok || s.FromRun != emitter.ID {
		t.Errorf("inherited issue = %+v, %v", s, ok)
	}

	// A join links its run to the emitting run too.
	joined := startLinked(t, r, tenant, at.ID)
	if linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: joined.ID, TenantID: tenant, Content: "event", LinkRunID: emitter.ID}); err != nil || linkErr != nil {
		t.Fatalf("AppendRunMessage: %v, link %v", err, linkErr)
	}
	if reread(t, r, joined.ID).LinkChainID != got.LinkChainID {
		t.Error("the joined run is not in the emitting run's chain")
	}

	// An emitting run of another tenant links nothing.
	foreign := Run{ID: uuid.NewString(), TenantID: otherTenant, AgentTypeID: seedRunAgentType(t, other, otherTenant, IdentityModeAutonomous).ID, CreatedBy: "trigger:t", LinkRunID: emitter.ID}
	if _, linkErr, err := other.CreateRun(ctx, foreign); err != nil || linkErr != nil {
		t.Fatalf("CreateRun across tenants: %v, link %v", err, linkErr)
	}
	if c := reread(t, other, foreign.ID); c.LinkChainID != "" || len(c.Sources) != 0 {
		t.Errorf("run linked across tenants: %+v", c)
	}
}

// A reference links only an object the tenant already holds, and marks it inferred.
func TestPostgres_RunLinkingReferences(t *testing.T) {
	r, tenant := testRunRepo(t)
	other, otherTenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-12", true)
	jira.Provider, jira.Object.Ref = RunSourceProviderAtlassian, "KORA-12"
	a := startLinked(t, r, tenant, at.ID, jira)

	start := func(repo *PostgresRepository, tenant, agentID string, refs ...RunReference) Run {
		t.Helper()
		run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: agentID, CreatedBy: "trigger:t", References: refs,
			Sources: []RunSource{linkSource(RunSourcePullRequest, "github:github.com/o/r#"+uuid.NewString()[:4], true)}}
		if _, linkErr, err := repo.CreateRun(ctx, run); err != nil || linkErr != nil {
			t.Fatalf("CreateRun: %v, link %v", err, linkErr)
		}
		return reread(t, repo, run.ID)
	}
	b := start(r, tenant, at.ID,
		RunReference{Provider: RunSourceProviderAtlassian, Ref: "KORA-12"},
		RunReference{Provider: RunSourceProviderPlane, Ref: "KORA-12"})
	if b.LinkChainID == "" || b.LinkChainID != reread(t, r, a.ID).LinkChainID {
		t.Fatalf("chains = %q, %q, want one", b.LinkChainID, reread(t, r, a.ID).LinkChainID)
	}
	if s, ok := sourceByKey(b, jira.Object.Key); !ok || s.Origin != RunSourceInferred || s.FromRun != "" || s.Kind != RunSourceIssue {
		t.Errorf("inferred issue = %+v, %v", s, ok)
	}
	var origin string
	if err := r.pool.QueryRow(ctx, `SELECT origin FROM run_objects WHERE run_id = $1 AND object_key = $2`, b.ID, jira.Object.Key).Scan(&origin); err != nil || origin != "inferred" {
		t.Errorf("run_objects origin = %q, %v", origin, err)
	}

	// An object no run holds is never inferred, and starts no chain.
	if c := start(r, tenant, at.ID, RunReference{Provider: RunSourceProviderAtlassian, Ref: "KORA-99"}); c.LinkChainID != "" || len(c.Sources) != 1 {
		t.Errorf("unheld reference linked: %+v", c)
	}
	// A join cites keys in order. An object the run holds takes none of the three slots.
	refs := []RunReference{{Provider: RunSourceProviderAtlassian, Ref: "KORA-12"}}
	for _, key := range []string{"KORA-20", "KORA-21", "KORA-22"} {
		held := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/"+key, true)
		held.Object.Ref = key
		startLinked(t, r, tenant, at.ID, held)
		refs = append(refs, RunReference{Provider: RunSourceProviderAtlassian, Ref: key})
	}
	if linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: a.ID, TenantID: tenant, Content: "join", References: refs}); err != nil || linkErr != nil {
		t.Fatalf("AppendRunMessage: %v, link %v", err, linkErr)
	}
	joined := reread(t, r, a.ID)
	for _, key := range []string{"KORA-20", "KORA-21", "KORA-22"} {
		if s, ok := sourceByKey(joined, "atlassian:acme.atlassian.net/"+key); !ok || s.Origin != RunSourceInferred {
			t.Errorf("join's inferred %s = %+v, %v", key, s, ok)
		}
	}

	// Another tenant's object is not held by this one.
	if d := start(other, otherTenant, seedRunAgentType(t, other, otherTenant, IdentityModeAutonomous).ID,
		RunReference{Provider: RunSourceProviderAtlassian, Ref: "KORA-12"}); d.LinkChainID != "" || len(d.Sources) != 1 {
		t.Errorf("reference linked across tenants: %+v", d)
	}
}

// A pull request the egress gateway saw a run open links the run the pull request's webhook starts.
func TestPostgres_RunLinkingObserved(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	build := startLinked(t, r, tenant, at.ID, linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-7", true))
	pr := linkSource(RunSourcePullRequest, "github:github.com/o/r#70", true)
	observed := pr
	observed.Kind, observed.Origin = RunSourcePullRequest, RunSourceObserved
	if linkErr, err := r.LinkRunSources(ctx, tenant, build.ID, []RunSource{observed}); err != nil || linkErr != nil {
		t.Fatalf("LinkRunSources: %v, link %v", err, linkErr)
	}
	if s, ok := sourceByKey(reread(t, r, build.ID), pr.Object.Key); !ok || s.Origin != RunSourceObserved {
		t.Fatalf("observed pull request = %+v, %v", s, ok)
	}
	review := startLinked(t, r, tenant, at.ID, pr)
	if review.LinkChainID == "" || review.LinkChainID != reread(t, r, build.ID).LinkChainID {
		t.Errorf("review run is not in the build run's chain")
	}
	if _, ok := sourceByKey(review, "atlassian:acme.atlassian.net/KORA-7"); !ok {
		t.Error("review run did not inherit the issue")
	}
	if _, err := r.LinkRunSources(ctx, "other-"+tenant, build.ID, []RunSource{observed}); !errors.Is(err, ErrNotFound) {
		t.Errorf("objects for another tenant's run: err = %v, want ErrNotFound", err)
	}
}

// The chain read lists the chain's runs in scope, oldest first and capped, leaves out deleted runs
// and other tenants, and labels the chain from its earliest run whoever may read that run.
func TestPostgres_LinkChainRuns(t *testing.T) {
	r, tenant := testRunRepo(t)
	_, other := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	del := seedRunAgentType(t, r, tenant, IdentityModeDelegated)
	otherAt := seedRunAgentType(t, r, other, IdentityModeAutonomous)
	jira := linkSource(RunSourceIssue, "atlassian:acme.atlassian.net/KORA-12", true)
	pr := linkSource(RunSourcePullRequest, "github:github.com/o/r#7", true)
	repo := linkSource(RunSourceRepository, "github:github.com/o/r", false)

	a := startLinked(t, r, tenant, at.ID, repo, jira)
	b := startLinked(t, r, tenant, at.ID, pr, jira)
	c := startLinked(t, r, tenant, del.ID, pr)
	d := startLinked(t, r, tenant, at.ID, pr)
	startLinked(t, r, other, otherAt.ID, jira)
	for i, id := range []string{a.ID, b.ID, c.ID, d.ID} {
		if _, err := r.pool.Exec(ctx, `UPDATE runs SET created_at = now() - make_interval(mins => $2) WHERE id = $1`, id, 10-i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET deleted_at = now() WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	chain := reread(t, r, b.ID).LinkChainID
	if runs, _, err := r.linkChainRuns(ctx, other, chain, RunScope{AgentTypeIDs: []string{otherAt.ID}, Vis: RunVisibility{SeeAll: true}}, 100); err != nil || len(runs) != 0 {
		t.Errorf("another tenant read the chain: %v, %v", runIDs(runs), err)
	}

	for _, tc := range []struct {
		name  string
		scope RunScope
		limit int
		want  []string
	}{
		{"a delegated run the caller did not start", RunScope{AgentTypeIDs: []string{at.ID, del.ID}, Vis: RunVisibility{Subject: "bob"}}, 100, []string{a.ID, b.ID}},
		{"delegated read", RunScope{AgentTypeIDs: []string{at.ID, del.ID}, Vis: RunVisibility{SeeAll: true}}, 100, []string{a.ID, b.ID, c.ID}},
		{"the caller started the delegated run", RunScope{AgentTypeIDs: []string{del.ID}, Vis: RunVisibility{Subject: "trigger:t"}}, 100, []string{c.ID}},
		{"capped", RunScope{AgentTypeIDs: []string{at.ID, del.ID}, Vis: RunVisibility{SeeAll: true}}, 2, []string{a.ID, b.ID}},
		{"no agent in scope", RunScope{Vis: RunVisibility{SeeAll: true}}, 100, nil},
		{"the caller's own runs of any agent", RunScope{Vis: RunVisibility{Subject: "trigger:t"}, Own: true}, 100, []string{a.ID, b.ID, c.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs, label, err := r.linkChainRuns(ctx, tenant, chain, tc.scope, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			if got := runIDs(runs); !slices.Equal(got, tc.want) {
				t.Errorf("runs = %v, want %v", got, tc.want)
			}
			if label != jira.Label {
				t.Errorf("label = %q, want %q", label, jira.Label)
			}
			for _, run := range runs {
				if run.AgentName == "" || run.LinkChainID != chain {
					t.Errorf("run %s = %+v, want a list row of the chain", run.ID, run)
				}
			}
		})
	}

	// A deleted earliest run no longer labels the chain.
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET deleted_at = now() WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, label, err := r.linkChainRuns(ctx, tenant, chain, RunScope{Vis: RunVisibility{SeeAll: true}}, 100); err != nil || label != pr.Label {
		t.Errorf("label after deleting the earliest run = %q, %v; want %q", label, err, pr.Label)
	}
}
