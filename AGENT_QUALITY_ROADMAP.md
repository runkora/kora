# Kora: making agent mistakes harder to introduce

Scope of the review: `AGENTS.md`, `CONTRIBUTING.md`, `.golangci.yml`, `rules/`, the Makefile, `scripts/check-scope.sh`, the CI workflows, `.claude/`, and the structure of `backend/` (about 146k lines of non-test Go and 146k lines of test Go). Findings come from greps and one timed build. The full CI was **not** run and not all 1,272 Go files were read. Items marked *verify* are inferences.

## The pattern behind most findings

The repo's strongest assets are the ruleguard rules with ADR-citing messages, the scoped `make check`, and the `docs-check` drift guard. Its weak points are all the same shape: a rule is **stated** but not **enforced**, or a check **exists** but isn't in the loop agents actually run.

## Findings and recommendations

### A. Close the biggest feedback gaps

**R1. Run the Postgres tests in CI.** *Complexity: low.*
- **Problem:** `AGENTS.md` says "CI does not run these." There are 238 `TestPostgres_*` functions across 25 files, and the SQL queue and claim logic lives in them. Fifteen of them `t.Skip("database unreachable")`, so a misconfigured run passes silently.
- **Files:** `.github/workflows/backend-ci.yml`, `Makefile` (`test-postgres`), `backend/internal/*/…_postgres_test.go`.
- **Technique:** add a `postgres:` service container to a CI job. Run `go test -run Postgres -p 1`. Add a `testdb.Require(t)` helper that fails instead of skipping when `KORA_REQUIRE_DB=1`.
- **Verify:** introduce a deliberately broken `FOR UPDATE SKIP LOCKED` query on a branch and confirm CI goes red. Confirm the job reports 0 skipped DB tests.

**R2. Remove the shared-database ordering coupling.** *Complexity: medium.*
- **Problem:** the Makefile says "One package at a time: the event relay test asserts a gapless seq, which another package's event cleanup breaks." That is cross-package shared state, and it forces `-p 1`.
- **Technique:** a schema or database per test package (`CREATE DATABASE … TEMPLATE kora_test`). Then drop `-p 1` and run `-shuffle=on`.
- **Verify:** `go test -shuffle=on -count=3` passes with parallel packages.

**R3. Add a hermetic "tier 2" verification target so the factory doesn't need a cluster.** *Complexity: medium to high.*
- **Problem:** the only integration suite is `backend/tests/integration/policy/authz_test.go`. It needs a full k3d cluster, which takes about 20–40 minutes. The three `test-agent-*` scripts need the same cluster. None of them run in CI. `verify-prs/SKILL.md` tells headless agents to say what they could not verify.
- **Technique:**
  - Add `envtest` (controller-runtime) for `internal/operator`.
  - Add in-process composition tests that wire real services, the real middleware chain and real Postgres over `httptest`.
  - Add a nightly k3d-in-CI job (kind or k3d on a runner) that runs `make test-integration` and the scaling scripts.
- **Verify:** a PR that breaks route registration, as in the "registered-but-unroutable" failure that `verify-prs` describes, fails tier 2 in under 5 minutes with no cluster.
- **Cost note:** emit one summary line per package (`gotestsum --format dots-v2`) so agents don't spend tokens on full test output.

### B. Architecture and static analysis

**R4. Enforce feature independence mechanically.** *Complexity: low.*
- **Problem:** `AGENTS.md` says "Feature packages must not import each other" and that "all conventions are mechanically enforced." No depguard rule for it was found. `egressgw` imports `credentials` in 56 places (`backend/internal/egressgw/*`). It may be legitimate, but it is undocumented and unenforced.
- **Technique:** `go-arch-lint` or `arch-go`, or per-directory depguard lists. Rules: `platform` never imports features; features import only `platform` plus an explicit allowlist; `cmd/X` imports only its own features. Decide whether `credentials` belongs in `platform`.
- **Verify:** a test import of `identity` from `triggers` fails `make check` with a message naming the ADR.

**R5. Test the lint rules and their exclusions.** *Complexity: low to medium.*
- **Problem:** `rules/README.md` states there is no lint-rule test harness. `.golangci.yml` itself records a past silent failure: "a text filter naming the function is a silent no-op." There are roughly 18 path and text-regex exclusions, and none are tested. A broken exclusion either disables a rule or blocks work.
- **Technique:** a `rules/testdata/{good,bad}` corpus with expected-diagnostic assertions (ruleguard supports `analysistest`-style `// want`). Keep it in a separate Go module so `backend/go.mod` stays lean, which was the stated reason for skipping tests.
- **Verify:** deleting a rule or breaking an exclusion regex fails `make check`.

**R6. Make `//nolint` honest.** *Complexity: low.*
- **Problem:** `AGENTS.md` and `CONTRIBUTING.md` say never add inline `//nolint`, but there are 78. About 46 are `//nolint:errcheck`, while `errcheck` is *disabled* in `.golangci.yml`, so the directives are noise. `.golangci.yml` still has `errcheck:` settings for a disabled linter. Agents copy these patterns, for example `defer resp.Body.Close() //nolint:errcheck` repeated through `platform/clients/*`.
- **Technique:** configure `nolintlint` with `allow-unused: false, require-specific: true, require-explanation: true`. Strip the dead directives. Either enable `errcheck` with a baseline, or delete its config. Add a CI baseline-ratchet so the count can only go down.
- **Verify:** the count of `//nolint` directives is monotonic non-increasing, and a new unused directive fails.

**R7. Lint tests too.** *Complexity: low.*
- **Problem:** `run.tests: false` and exclusion `.*_test\.go$` mean tests, 50% of the code, get only `go vet`.
- **Technique:** a second reduced pass over tests with `govet`, `staticcheck`, `errorlint`, `thelper`, `tparallel` and `usetesting`. Add `forbidigo` to ban `time.Sleep` in tests, with a baseline of the 55 existing uses.

**R8. Replace string-typed state with checked enums.** *Complexity: medium.*
- **Problem:** `RunState` (`agents/models.go:485`) is a plain string type. `agents/postgres.go` has about 23 SQL sites that touch `state`. No single transition table was found (*verify*), so an agent can invent or skip a transition.
- **Technique:** the `exhaustive` or `go-check-sumtype` linter for switch coverage. One `validTransitions` table used by both Go and the SQL `UPDATE … WHERE state = ANY(...)`. A `CHECK (state IN (...))` constraint on the column (*verify* whether it exists).
- **Verify:** adding a new `RunState` constant without handling it fails lint.

**R9. Narrow weak types at the edges.** *Complexity: medium.*
- **Problem:** 1,225 `any`/`interface{}` uses in non-test code, 442 of them `map[string]any`, in a 146k-line security-sensitive codebase.
- **Technique:** a ruleguard or `forbidigo` rule banning `map[string]any` outside an allowlist of boundary packages (JSON passthrough, declarative resources, tool schemas), baseline-ratcheted. This blocks new weak types without a rewrite.

**R10. Stop agents copying bad exemplars.** *Complexity: low.*
- **Problem (stale references):**
  - `.golangci.yml` points to `docs/adr/0022-opentelemetry-observability-discipline.md` and `docs/adr/0005-…md`. ADR files are now date-named, so these paths don't exist.
  - ADR-00NN numbers appear in docs (ADR-0042 11 times, ADR-0005 9 times). `rules/README.md` has a typo, `[ADD-0022]`.
  - Two overlapping docs cover the same topic: `docs/architecture/policy.md` and `policy-plane.md`.
  - `cmd/example` and `internal/example` are "reference, not production", with a separate test env var (`KORA_EXAMPLE_TEST_DB_URL`).
- **Technique:** extend `scripts/docs/check-docs.sh` to fail on unresolvable `ADR-NNNN` and `docs/adr/…` references. Merge or cross-link the policy docs. Mark the legacy-handling code with a dated `Remove-after:` comment. The legacy-destination-rule code at `agents/k8s.go:2061` is one example.

**R11. Shrink the giant files and packages.** *Complexity: high.*
- **Problem:** `inferencegw/service.go` is 2,778 lines, `triggers/postgres.go` 2,424, `agents/k8s.go` 2,308. `internal/agents` is 22k lines in one flat package. Agents pay context cost and mis-edit these files. `gocyclo` is at 15, but there is no file-size or package-size ratchet.
- **Technique:** a file-length and `funlen` ratchet. Split along the existing repository, service and handler seams. Add the `interfacebloat` linter to enforce the "narrow interface" principle that `AGENTS.md` states but doesn't enforce. The 1,200 to 1,900-line `mocks_test.go` files in four packages are the symptom.

### C. Testing quality

**R12. Make time deterministic.** *Complexity: low to medium.*
- **Problem:** 55 `time.Sleep` calls and zero `Eventually` in tests. Top files: `platform/clients/routescopes/keepregistered_test.go` (7), `identity/debounce_test.go` (6), `inferencegw/providers/registry/watcher_test.go` (5). 161 `time.Now()` calls in non-test code, and a clock abstraction in only a few places.
- **Technique:** `testing/synctest` (stable in the Go 1.27 in use) for sleeps. A `platform/clock` interface for time-driven logic (schedulers, budgets, leases).
- **Verify:** a `-count=50 -race` run shows 0 flakes in those files, and the sleep baseline shrinks.

**R13. Add leak, fuzz and property tools.** *Complexity: low per package.*
- **Problem:** the module has no `goleak`, no `Fuzz*` functions and no property-testing library (checked `go.mod` and greps), against 74 `go func` sites and many parsers.
- **Technique:**
  - `goleak.VerifyTestMain` in packages that spawn goroutines.
  - `go test -fuzz` for the webhook and signature parsing in `triggers`, the ACP and event parsing in `sessionmanager`, and the YAML in `platform/declarative`.
  - `pgregory.net/rapid` for queues and state machines (see R16).
- **Verify:** a seeded goroutine leak fails a test, and fuzz corpora are checked in.

**R14. Mutation testing and a changed-lines coverage gate.** *Complexity: medium.*
- **Problem:** `codecov-action` has `fail_ci_if_error: false` and no threshold. Line coverage doesn't show whether the tests would catch a wrong condition.
- **Technique:** a patch-coverage gate on changed lines only (Codecov patch status or `diff-cover`). A nightly mutation run (`gremlins` or `go-mutesting`) on `platform/policy`, `agents/scope_ceiling.go`, `platform/token` and `inferencegw/budget_counter.go`.
- **Verify:** the survivor count is tracked, and a PR that adds an untested branch is flagged.

**R15. Reduce mock-versus-SQL redundancy.** *Complexity: medium (*verify* first).*
- **Problem:** hand-written repository mocks (for example `mockRepository` in `triggers/mocks_test.go`, 88 methods) restate what the author thinks the SQL does. Real SQL behavior is tested separately in the Postgres suite. For SQL-heavy services (the trigger queue, run queue, grading jobs), service tests against a mock add little over R1.
- **Technique:** run service-level tests for those features against real Postgres, and keep mocks only for external HTTP. The overlap was not audited test by test, so measure it with a mutation run before deleting anything.

### D. Formal verification and model checking

Ranked by risk times tractability:

| # | Logic | Files | Technique | Complexity |
|---|---|---|---|---|
| R16 | **Delegation ceiling**: an agent never holds more than its delegator | `agents/scope_ceiling.go`, `platform/policy/{delegation,hierarchy,evaluator}.go`, `policyservice/bundle/authz.rego` | `rapid` properties (subset, monotonicity, fail-closed on unbound tokens). A differential test that the Go evaluator and the Rego agree on random inputs, which also checks whether the semantics are implemented twice (*verify*). Optionally an Alloy small-scope model. | Medium |
| R17 | **Run lifecycle** | `agents/models.go`, `agents/postgres.go` | Transition table (R8), plus a `rapid` state-machine test over real Postgres. | Medium |
| R18 | **Queue claim, lease and reclaim** (no double-claim, no lost job) | `triggers/postgres.go`, `agents/run_queue*`, grading jobs | A TLA+/PlusCal model of the claim, lease and reclaim protocol. Postgres concurrency stress under `-race`. | High |
| R19 | **Outbox relay gapless seq** | `koraevents/`, `platform/events/` | A model of a late-committing producer, plus a concurrent stress test. Today this is covered by one test that forces `-p 1`. | High |
| R20 | **Budget never exceeded and recorded once per period** | `inferencegw/budget_counter.go`, `policyservice/bundle/budget.rego` | Properties with a fake clock. | Medium |

Verify each by seeding a bug (a cross-tenant claim, an extra scope) and confirming the property or model catches it.

### E. Runtime correctness

**R21. A runtime invariant helper plus injected clock and IDs.** *Complexity: low.*
- **Technique:** `platform/invariant.Check(ctx, cond, name)`. It panics under test, and in production it logs, increments a `kora_invariant_violations_total` metric and fails closed. Put it at run-state transitions, queue claim counts, non-negative budgets, and the scope ceiling. Add injected `Clock` and `IDGen` (95 `uuid`/`rand` sites), then a ruleguard rule banning `time.Now()` and `uuid.New` in the scheduler, scaler and budget packages, with a baseline.
- **Verify:** a seeded violation shows on the metric in a test.

**R22. Deterministic simulation of the schedulers and queues.** *Complexity: high.*
- **Technique:** a fake clock, a seeded RNG and an in-memory repository, run across N seeds nightly. R12 and R21 are the prerequisites.

**R23. Audit-event contract test.** *Complexity: medium.*
- **Problem:** `AGENTS.md` says "Audit everything: all actions must emit events", with no check.
- **Technique:** a test that iterates the registered mutating routes (the route registry exists in `routescopes`) and asserts each emits an event or is on an explicit exemption list.

### F. Shorten the time from mistake to discovery

Measured: a cold build of one small package took about 40s, and a warm test took about 7s. `golangci-lint` comments in the repo cite about 6 minutes cold. Today an agent first learns of most failures at the pre-commit hook or in CI. `.claude/settings.json` contains only `includeCoAuthoredBy: false`.

**R24. Claude Code hooks.** *Complexity: low.*
- **Technique:**
  - A `PostToolUse` hook on `Edit`/`Write` of `*.go` that runs `gofmt -l` and `go build`/`go vet` on that package only. A second hook runs `golangci-lint run --new-from-rev=HEAD` on the changed package.
  - A `Stop` hook that runs `make check` and blocks completion on failure (exit code 2).
  - The ruleguard messages already tell agents the fix, so surface them as-is.
- **Verify:** time from edit to first diagnostic is under 10 seconds, and the share of PRs failing CI on lint trends to near zero.

**R25. Bake the toolchain into the factory sandbox image.** *Complexity: low.*
- **Problem:** in the review sandbox the first `go` command downloaded `go1.27.4`, because the image toolchain differs from `backend/go.mod`. Every fresh builder and verifier pays that download.
- **Technique:** pin and pre-warm Go, the module cache and `golangci-lint` in the `kora-development` image. Add a `make verify` that prints one compact pass/fail summary.

**R26. Enforce process rules in CI.** *Complexity: low.*
- **Problem:** "ADR before implementation is a hard rule", but no check for it was found.
- **Technique:** `scripts/check-adr.sh` requiring an ADR or PRD change for a new `backend/internal/*` package, a new `cmd/*`, or a new migration. Add a PR-template field for which of the "three questions" the change touches.

### G. Agent instructions, skills and prompts

**R27. Cut `AGENTS.md` (400 lines) down and make its claims true.** *Complexity: low.*
- **Remove (duplicated or already enforced with a better message in the tool):**
  - Both rule tables, which are copied again in `rules/README.md`, the `.golangci.yml` comments and `docs/contributing/backend-golden-path.md`.
  - The Hades ESLint table and the Hades-to-HTML mapping, which lint reports at fix time.
  - The roughly 35-line per-package Postgres test table. It is a stale-prone changelog that nothing verifies, so replace it with "tests named `TestPostgres_*` need `KORA_TEST_DB_URL`".
  - The port and binary tables already guarded by `docs-check`, and the "Design Principles" and "Security Guidelines" bullets, which an agent can't act on.
- **Move to scripts:** the auth `curl` recipe and the `$KORA_TOKEN not available in subprocess shells` workaround become `scripts/kora-curl.sh`. The long `make check` explanation moves to `make help` output.
- **Make true, or delete:** claims with no enforcement found are feature independence (R4), ADR-before-implementation (R26) and no inline `//nolint` (R6). No rules were found for "all log calls take ctx first" or "no `fmt.Print*`" (*verify*).
- **Keep:** the three-questions framing, the PRD → ADR flow and the narrow-interface principle (once R11 enforces it).

**R28. Skills.** *Complexity: low.*
- `new-feature`, `ui-component` and `verify-prs` (294, 339 and 211 lines) are judgment workflows, so keep them. Move their deterministic checks into scripts they call. The Hades tier placement could be an ESLint boundary rule, for example `eslint-plugin-boundaries`. Update `verify-prs` after R3 so it references the hermetic tier instead of "flag what could not be verified."
- **Verify:** `AGENTS.md` shrinks and every remaining "must" maps to a failing check.

## Prioritised roadmap

| Phase | Items | Why first |
|---|---|---|
| **0: quick wins (all low complexity)** | R1, R4, R6, R10, R24, R25 | These close gaps where a rule is stated but not enforced, or where a check exists but doesn't run. They need no design work. |
| **1: trust the gates** | R5, R7, R12, R13, R26, R27 | Lint rules and tests become reliable, and instructions match reality. R12 and R13 are the prerequisites for R22. |
| **2: hermetic verification for the factory** | R3, R2, R14, R8, R21, R23 | Agents get real end-to-end verification without a cluster or tokens. |
| **3: critical-logic assurance** | R16, R17, R20, then R18, R19 | Property tests first, models for the queues and outbox. |
| **4: structural debt** | R9, R11, R15, R22 | Slow, and safer once Phases 0–2 guard against regressions. |

## What was not verified

- Test redundancy (R15), whether the Go and Rego authz evaluators duplicate each other (R16), and whether DB `CHECK` constraints exist (R8) need a deeper read.
- Frontend: only sampled. Its unit, integration and Playwright setup, and the Hades ESLint rules, look strong. It has 289 test files against 991 source files and four `eslint-disable` uses.
- The `inferencegw/providers/bedrock` references under `platform/` are in comments only, not imports.
