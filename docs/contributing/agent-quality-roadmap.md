# Keeping agent changes correct from spec to production

Audit of local main at `95262447` · 12 December 2026

**Start by making existing tests run where they matter.** A migration can pass the local test selection without exercising its consumer. The factory can get a green backend job without exercising the database. Even a passing test named for burst coalescing says nothing about how many reloads occurred. The first milestone is to catch those three mistakes with deliberately broken changes.

## Evidence and limits

I traced the repository instructions, four checked-in skills, local example prompt, Go and TypeScript code, test selection, hooks and Actions. I ran `bash scripts/check-scope.sh` with one temporary untracked file at a time in a clean linked worktree, removing each before the next. These are observed selections, excluding always-on version and secret checks.

| Probe | Selected locally |
| --- | --- |
| Go file under backend/internal/platform/storage | Backend, Go tests for storage and policyservice/bundle |
| SQL file under backend/cmd/kora-agents/migrations | Backend and docs, Go tests only for cmd/kora-agents/migrations |
| YAML file under .github/workflows | No additional group |

`git grep -h '^func TestPostgres_' -- backend` found 238 declarations, including three example tests with separate setup. This counts source declarations, not successful executions. No production prompt export, historical failure rates, cluster runs or latency traces were used. Timing risks below are source findings, not measured flakes. The factory stages follow `README.md`. Proposed checks and thresholds are acceptance criteria, not current capabilities.

## Delivery order

| Priority | Team owns | Factory owns | Exit condition |
| --- | --- | --- | --- |
| P0, first | Local SQL verification A, scope B, watcher tests C, example D | Capture baseline and publish evidence E, then consume A–D | Seeded failures caught before human QA, skipped work visible |
| P1, next | Boundaries F, state G, trigger inputs H, instructions I | Run deployed scenarios J against the reviewed revision, apply I to spec and review | A broken route and a missing state fail automatically, no manual log reading on success |
| P2, after executable contracts | Scheduling K, session model L, runtime checks M | Replay counterexamples in A, schedule larger runs and triage violations | Every model failure has a replay case or documented abstraction mismatch |

Within a row, work can proceed in parallel except where a dependency is named. Low complexity means a local rule or test. Medium spans packages or tools with an existing contract. High coordinates environments, concurrency or a new representation. These describe coupling, not duration. Use the PRD and agreed ADR process in `AGENTS.md` before significant design changes, particularly H and K–M. This audit records proposals only.

**Architecture constraints.** Identity work must preserve the verified tenant, actor and delegator. Access checks must precede side effects and retain existing policy decisions. Connection tests use brokered test identities and synthetic upstreams. No new agent credential, permission or production access is needed. Each item below names its main concern. The other two remain unchanged unless explicitly tested.

## P0 · Make a green check meaningful

### A · Keep SQL verification local · Low · Identity and access

`Makefile` targets test and test-postgres differ. `.github/workflows/backend-ci.yml` runs the former. The latter creates kora_test in a named local container, migrates it and serializes packages because event cleanup can interfere with sequence tests. Even the full local check omits this lane. See `backend/internal/identity/session_postgres_test.go`, `backend/internal/agents/run_queue_postgres_test.go` and `backend/internal/koraevents/postgres_test.go`.

Keep SQL outside CI. For changes to product queries, run the existing local Postgres target and record the relevant test outcomes in the review. For the separate example database, follow the [backend guide](backend-golden-path.md). Keep missing prerequisites visible.

**Verify** locally with a fresh disposable database. Confirm the named tests executed and that a deliberate rollback regression fails.

### B · Route changes to their consumers · Medium · All three

`scripts/check-scope.sh`, `.githooks/pre-commit`, `Makefile` and `.github/workflows/ci.yml` distribute selection logic. The probes above show why a passing local test subset can miss behaviour. Compilation in vet or lint cannot validate an importer’s assertions. The existing bundle special case is a useful precedent.

Add a fast advisory command for edits. Use Go list -deps -test -json to reverse production and test imports for changed platform packages. Route migrations explicitly to the owning repository suite in A and embedded migration consumers. Use a full fallback for graph errors, deletions and unclassified services. Add actionlint for workflow changes. Keep broad CI and pre-commit checks. Test local and CI routing with the same path fixtures, allowing deliberate differences.

**Verify** replay the three probes plus a deleted package, chart, declarative guide and frontend setup file. Require a storage consumer, agents repository tests and actionlint respectively for the original probes. Compare detected failures and warm p95 against the existing hook before adding work to it.

### C · Assert reload behaviour · Low · Identity

In `backend/internal/identity/debounce_test.go` the NoPostCancelReload cases write and cancel without observing that a timer was armed. BurstCoalesced sleeps 500 ms and checks goroutine exit. These duplicate the exit assertion while allowing zero or repeated reloads. Registration also relies on 50 ms sleeps.

Separate the event/timer loop in `backend/internal/identity/service.go` from filesystem registration. Use a channel event source, counting reload callback and Go testing/synctest for the loop. Keep one real filesystem test per adapter with a ready signal and bounded completion. Retain distinct coverage of cancellation and empty paths.

**Verify** require one reload after a burst, zero after cancellation with an armed timer, and two for separated bursts. Disable the callback and then invoke it twice. Each mutation must fail. Repeat with -race -shuffle=on -count=100 and record the seed.

### D · Repair the example agents copy · Low · Access

**Implemented in this worktree.** The service uses a two-method interface and the binary wires the controller. Local example tests cover outer transaction rollback.

`docs/contributing/backend-golden-path.md` directs readers to `backend/internal/example/{handlers,service,postgres}.go`. The constructors accept Repository despite the consumer-interface rule. The raw pgx pool is a misleading template for event producers, which need transaction-aware storage. The example has its own schema and is outside the product event path.

Make the example service take its actual methods and the controller take only what it calls. Show the production storage and event pattern alongside the example using `backend/internal/triggers/outcomes.go` and `backend/internal/platform/storage/pool.go`. Label example-only setup and remove duplicated snippets where a symbol link suffices.

**Verify** compile a minimal fake, add an unrelated method to the wiring union in a fixture and confirm the fake still builds. Demonstrate that rollback leaves no outbox row in the production example using A.

### E · Give the factory test results it can act on · Medium · All three

`.claude/skills/verify-prs/SKILL.md` relies on manual verification and explicitly allows partial headless review. `deploy/local/declarative/agent.yaml` asks for correctness before style but gives no evidence format. It is an example, not evidence of the deployed prompt.

Have a trusted runner consume Go JSON, Vitest results and scenario exit codes. Store revision, spec criterion, selected suite, outcome, duration, failure location, replay command and artifact reference. Distinguish skipped, infrastructure error and failed assertion. Bind results to the actual tested tree and required jobs, respecting `.github/actions/merge-queue-tested/action.yml`. Keep redacted logs outside model context. Return a compact failure summary only when needed. A successful run needs no model call.

**Verify** replay a pass, failure, stale revision, skipped required test and unavailable database. Only the matching complete pass qualifies. Compare two equal batches of similar PRs by change class. Track p50/p95 edit-to-first-actionable-failure, PR-to-verified-feature, retries that pass unchanged, defects first found by human QA, and model input bytes spent on verification. Record cold and warm runs separately. Accept faster selection only with unchanged seeded defect detection and no rise in escaped defects.

## P1 · Prevent plausible but incorrect implementations

### F · Check the dependency graph and the checkers · Medium · Connections and access

**Partially implemented.** The [architecture tests](../../backend/tests/architecture/boundaries_test.go) cover production imports and direct Repository parameters at feature roots. Ruleguard covers raw pools in the example. Alias resolution and standard HTTP helpers remain follow-up work.

`AGENTS.md` describes mechanical enforcement more broadly than `.golangci.yml` and `rules/kora_rules.go` provide. A literal http.Client matcher does not express all ways to initiate HTTP. A blanket folder ban would also reject the documented egress gateway dependency on credentials in `backend/internal/egressgw/upstreamtransport.go` and `docs/code-organization.md`.

Use go/analysis with type information for production imports and union parameters. Permit same-feature subpackages, platform dependencies, explicit egress-to-credentials imports and composition in cmd. Reject reverse platform imports. After D, flag feature Repository union parameters by type identity, including aliases. Check standard HTTP helper calls and DefaultClient use outside approved transports. Exercise actual pinned lint configuration against positive and negative fixtures in a separate tools module, including path exclusions. Start new diagnostics in report mode.

**Verify** seed a sibling feature import, platform back edge, aliased union and http.Get. Assert diagnostic and suggested replacement for each. Keep egress wiring, typed clients, comments containing import paths and narrow interfaces green. Removing a rule must break its fixture.

### G · Share the run lifecycle contract · Medium · Access

`backend/internal/agents/models.go` already derives Terminal from OccupiesPod. `backend/internal/agents/run_state_test.go` checks declarations and SQL index parity, but its expected occupancy table omits terminated. The known-state test accepts either boolean. `frontend/src/shared/api.ts` mirrors the union. Under `frontend/src/app/(chat)/agents/[slug]/runs/[runId]`, `_lib/run-view.ts` defines ENDED and `_hooks/use-run.ts` repeats the decisions.

Keep an independent expected table covering every state exactly once, including terminated=false for occupancy. Fold the known-state loop into that table while retaining unknown-state, declaration and index checks. Generate TypeScript state metadata from Go and use one terminal predicate in both consumers. Keep budget details specific to budget exhaustion. Validate incoming unknown values explicitly.

**Verify** flip terminated occupancy, add an unclassified state and leave generated output stale in separate trials. Require failures for each. Replay terminal stream events through the hook and view and assert consistent final UI and preserved budget details.

### H · Confine legacy trigger fields to decoding · High · Identity and access

`backend/internal/triggers/models.go` exposes string Kind and TargetKind plus many conditional fields. AgentSlug is accepted but ignored. Both `service_lifecycle.go` and `declared.go` operate on CreateTriggerRequest. A future caller can mistake a compatibility field for authoritative identity.

Keep the wire format. Normalize API and declared inputs through one validated constructor with named kinds and distinct agent/routed targets. Exclude the supplied slug from the internal type. Preserve existing defaulting, rejection and ignored-field semantics. Keep authorization in the policy path and identity resolution in the trusted binder.

**Verify** run a differential corpus through both paths for omitted kind, incompatible routing, conflicting slug, sender restrictions and missing source. Assert identical canonical targets for equivalent requests, existing errors for invalid combinations and zero writes or grants on refusal.

### I · Shorten instructions and make review evidence explicit · Low · All three

`AGENTS.md` is 43,586 bytes at this revision. Its binary table omits egress-gateway and tool-gateway listed in `docs/code-organization.md`. `CLAUDE.md` already delegates to it. Keep that single entry point.

| Source | Remove or automate | Retain as judgment |
| --- | --- | --- |
| AGENTS.md | Replace binary, port, test-file and lint inventories with canonical links, generated test discovery and F diagnostics. Move token examples to local development docs. | Three questions, scope, safe commands, SQL test trigger, approval and escalation boundaries |
| .claude/skills/new-feature/SKILL.md | Reuse scripts/docs/check-docs.sh for index and link checks. Validate referenced PRD and ADR paths for work classified significant. | Problem framing, significance, alternatives, explicit agreement before implementation |
| .claude/skills/ui-component/SKILL.md | Delegate primitive and brand checks to frontend ESLint and manifest checks to hades-check. | Consumer fit, component tier, accessibility and interaction review |
| .claude/skills/architecture-diagrams/SKILL.md | Use the existing source/SVG check instead of asking agents to certify freshness. | Diagram scope and readability |
| .claude/skills/verify-prs/SKILL.md and deploy/local/declarative/agent.yaml | Replace repeated setup and log narration with E and J. | Human merge, close and rebuild decisions, unsupported scenarios and residual risk |

Proposed review prompt for a controlled trial: “For each acceptance criterion, cite matching evidence or mark it unverified. Report the highest-impact uncovered behaviour with a reproducible case. Flag any change in actor, policy decision or credential flow. Leave merge decisions to the reviewer.”

**Verify** compare old and new instructions on the same migration, UI, diagram and significant-feature tasks. Require fewer injected bytes, correct check selection, no missing approval and no claim of runtime success for skipped work. Confirm actual deployed prompts before rollout.

### J · Run the feature through ingress · High · All three

`backend/tests/integration/policy/authz_test.go` already exercises grant and gateway cases. The scaling, rollout and eviction targets in `Makefile` require live infrastructure. The verify-prs skill identifies registered but unreachable features as a recurring review concern.

Have spec review name observable success, denial and regression cases. A separate QA runner deploys the tested revision to an isolated disposable environment using `docs/contributing/local-development.md`. Verify image identity and readiness. Start with an authenticated run read via ingress, a denied actor and a cross-tenant request. For a write, check persisted state and expected audit event, and no business mutation on denial. For UI changes add a headless Playwright journey through the BFF. Use synthetic identities and fixtures, no shared developer session. Run expensive disruptive scenarios separately on relevant changes. Report via E.

**Verify** remove a route in a fixture, deploy a stale image and return success without persistence. Each must fail at the appropriate step. An unavailable environment must report unverified. Run twice to prove cleanup and require zero model turns to execute or classify a pass.

## P2 · Check concurrent histories and production assumptions

### K · Model claim ownership · High · Access

`backend/internal/agents/postgres.go` uses a microsecond timestamp as the claim token. AssignPod checks pending state and token before publishing placement. Release and reclamation introduce interleavings beyond individual examples in `run_queue_postgres_test.go`. Token reuse is a hypothesis to test, not an observed incident.

Model two workers, two runs and a bounded capacity in TLA+ with TLC. Include claim, release, stale recovery, reassignment, termination and transaction rollback. Check that only the current owner places a run, terminal runs stay terminal and concurrent admission respects a fixed limit. Explore repeated clock values separately from monotone time. State fairness and worker recovery assumptions for eventual progress. Replay traces against Postgres with explicit barriers and supplied times. Consider a separate generation token only if a reachable collision is reproduced.

**Verify** removing the ownership guard must yield a short counterexample. Save the trace and reproduce it in A. Publish bounds and explored states. Bounded success gives no proof outside those bounds.

### L · Specify session replacement atomically · High · Identity

`backend/internal/identity/session_repository.go` and `session_postgres_test.go` already cover rollback, competing switches and refresh races. The outstanding question is whether longer histories refine one atomic operation.

Define a sequential Go reference model over live sessions, refresh lineage, tenant and revocation. Record invocation and response intervals with synthetic IDs. Check bounded concurrent histories for a legal sequential ordering using Porcupine or a small exhaustive checker. A predecessor can be consumed once, failed transactions leave no successor and a successful switch links the new session to the selected tenant. Model ambiguous client outcomes separately from known rollback.

**Verify** replay competing switch, refresh and rollback with fixed schedules. A history with two successful consumptions must fail. Persist minimal failing histories and compare committed database rows against the model. Reserve a machine-checked inductive proof for the abstract single-consumption rule if assurance needs justify maintaining it.

### M · Observe invariant violations at runtime · Medium · All three

`backend/internal/agents/models.go`, `postgres.go` in the same package, `backend/internal/platform/storage/transaction.go` and `backend/internal/koraevents/postgres_test.go` separate state classification, transactional writes and asynchronous delivery. A zero-row stale claim is expected contention. A committed placement without its transactional event is a different failure.

At decision points count unknown states and rejected stale claims separately. Refuse new allocation on unknown occupancy. In tests assert placement and outbox insertion commit or roll back together. In staging reconcile sampled committed transitions with retained events after a measured relay grace period, accounting for retention and dead letters. Use stable event correlation where available, otherwise instrument the producer first. Use bounded metric labels and restricted traces. Never put credentials or tenant identifiers into labels. Start reconciliation in observation mode.

**Verify** inject an unknown state, a stale claim, a delayed relay, a rolled-back write and an omitted event in disposable fixtures. Expect blocked allocation, ordinary contention, no premature alert, no orphan and one overdue alert respectively. Measure detection latency and false positives under replay before paging anyone.
