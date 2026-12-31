# kora Development Guide for AI Agents

## Project Overview

kora is **the control plane for AI agents**, the agentic engineering platform that closes the gap between an agent running on a developer's laptop and a secure, governed agent running in production. It is _not_ an agent framework, a model router, or an LLM wrapper.

The platform answers three questions for every agent that goes into production, and the architecture is organised around them:

- **Who is this agent?** Every agent gets a machine-verifiable identity at deploy time. Humans and agents share one identity model; a person can delegate to an agent with defined scope and full accountability, and the agent can never access more than the delegator.
- **What can it access?** Every action is checked against policy _before_ it executes. Admins define what each agent can do down to the individual tool; everything outside that list is rejected and logged. Enforcement happens at the edge inside each pod. The agent is never trusted to behave.
- **How does it connect?** Agents never handle credentials. The platform intercepts outbound calls and injects credentials just-in-time, deferring to the upstream system as the authority on what a user can access. A Claude Code or Codex instance drops in without modifying its auth handling.

Underneath, kora is established platform engineering applied to a new domain: SPIFFE workload attestation, OPA policy-as-code, Istio/Envoy at the edge, all Kubernetes-native and standards-based. Every agent action traces back to the human who initiated it and the policy that authorised it.

**These three questions guide architectural decisions.** When you propose a change, be explicit about which one it touches and how it preserves the others.

The architecture overview is in [ARCHITECTURE.md](ARCHITECTURE.md), the binary and port map in [docs/code-organization.md](docs/code-organization.md), and the decision history in the [ADR index](docs/adr/README.md). Check them before assuming a capability exists.

## Development Workflow

kora follows a **PRD → ADR → implementation** process for new features and significant changes: write a PRD (`docs/prd/`, from `docs/prd/template.md`) defining the problem and solution; then, once it's agreed, an ADR (`docs/adr/`, Context → Options → Decision → Consequences) capturing the technical approach and the "why"; then implement against the agreed docs, referencing them in commits and the PR. Bug fixes and minor changes skip the PRD/ADR. **An ADR before significant implementation is a hard rule**: architectural decisions are captured in an ADR the PR references, never inline in a PR.

Setup, conventions, and the quality gate: [CONTRIBUTING.md](CONTRIBUTING.md#2-development-workflow).

**The three questions are the spine of every architectural decision.** Be explicit about which one a change touches (_Who is this agent? What can it access? How does it connect?_) and how it preserves the others.

## Development Setup

**Language**: Go 1.27.5 (control plane)

Local development runs in Kubernetes. There is one environment. For the full walkthrough see **[docs/contributing/local-development.md](docs/contributing/local-development.md)**.

**First run:**

```bash
make setup   # once per machine: generate .env, install tools, git hooks, local DNS, mkcert TLS
make up      # backing services, k3d cluster, migrations, operator (SPIRE + Istio + kora), tenants, workloads. Idempotent.
make auth    # Device Authorization Grant → dev@local.runkora.io / password. Token → /tmp/kora_credentials.json
```

`make up` is idempotent: re-run it whenever the cluster drifts. `make down` tears it down. The inner loop is `make redeploy` (`SERVICE=<name>` narrows it to one service).

**Calling authenticated kora APIs (curl):**

Read the token inline from `/tmp/kora_credentials.json`; `$KORA_TOKEN` is not available in subprocess shells. Use `curl -sk` against the cluster ingress.

```bash
# Standard pattern for any authenticated API call
TOKEN=$(jq -r '.access_token' /tmp/kora_credentials.json) && curl -sk \
  -H "Authorization: Bearer $TOKEN" \
  https://api.local.runkora.io/v1/models

# POST example (inference gateway)
TOKEN=$(jq -r '.access_token' /tmp/kora_credentials.json) && curl -sk -X POST \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"model":"bedrock/claude-sonnet-4-5-20250929-v1","max_tokens":50,"messages":[{"role":"user","content":"Hello"}]}' \
  https://api.local.runkora.io/v1/chat/completions | jq .
```

**Endpoints:** dashboard `https://local.runkora.io`, backend API `https://api.local.runkora.io`.

**In-cluster ports** (each service binds these inside the mesh):

| Service               | Port   |
| --------------------- | ------ |
| Main API (`identity`) | `8080` |
| Inference Gateway     | `8081` |
| Policy Service        | `8083` |
| Policy Service (authz API) | `8084` |
| Triggers              | `8097` |
| Session Manager       | `8090` |
| Skills Service        | `8098` |
| Events                | `8099` |

(`kora-agents` binds `8080` in-cluster; the `operator`, `identity-proxy`, and `sandbox-exec` are not host-facing HTTP. See [code-organization.md](docs/code-organization.md) for the full binary/port map.)

**If a call returns `{"code":"unauthorized","message":"invalid or expired platform token"}` (the token expired):**

```bash
make auth-refresh   # rotate the token pair in /tmp/kora_credentials.json
```

If the refresh token itself is expired, run `make auth` to start a fresh session. Never refresh with raw `curl`: see `scripts/auth-refresh.sh` for why.

**Run the commit checks before committing. Green CI is the full gate:**

```bash
make check             # the fast commit tier for the groups the change touches: backend, docs, frontend; check-versions and the secret scan always run
make check-all         # every check, unscoped: tidy-check, generate-check, fmt-check, vet, fix-check, lint, brand-tags-check, migrate-lint, test, deadcode, secrets, docs-check, hades-check, frontend-check
make fmt frontend-fmt tidy fix   # rewrite files; the checks only verify formatting, go.mod and go fix
```

`make check` is fast and partial. A commit that passes it can still fail CI. It runs Go tests for changed packages without `-race` or coverage. Production Go changes under `backend/internal` also select the architecture and policy bundle tests. It does not run the tests of the packages that import them. fix-check, deadcode and the `-race` test of every package run in CI and `make check-all` only. A change to `go.mod`, `go.sum` or a file at the root of `backend/` runs every package's tests.

`make check` compares the branch with its merge base on `main`, including uncommitted and untracked files. `scripts/check-scope.sh` maps each path to the checks that read it. A change to the `Makefile`, `versions.hcl`, `.githooks/`, the check scripts, or a path the script does not know runs every group. So does a branch with no changes or no merge base. The Go test cache ignores files outside `backend/`. A change to `charts/`, `deploy/` or another file a backend test reads runs the Go tests uncached. `make check-all` always runs them uncached. The pre-commit hook runs `make check`. The checks run with `GOMAXPROCS` set to `CHECK_CPUS` (default 6). deadcode, docs-check, secrets, frontend-lint and frontend-type-check skip when their inputs match an earlier run on this machine, in any clone, that passed (secrets: that completed). `scripts/check-cache.sh` keeps the markers in `$XDG_CACHE_HOME/kora-check`, by default `~/.cache/kora-check`. vitest runs only the tests that import a changed module, and every test when a setup file, config, the lockfile or a non-module file changes. `make check-all` uses no markers.

`docs-check` (`scripts/docs/check-docs.sh`) guards the docs against drift: broken links, missing ADR/PRD index entries, dead `make` targets, a stale binary table, and hardcoded counts. All PRs must pass CI with zero issues.

## Key Conventions

An agent **must** follow these conventions when modifying this codebase. Run `make check` for automated feedback and review the design constraints below.

### Data & Storage

- **No ORMs**: All database access uses explicit SQL via `*storage.DB` (wraps `pgx/v5` pgxpool.Pool)
- **No `database/sql`**: Use `pgx/v5` exclusively. `errors.Is(err, pgx.ErrNoRows)` for not-found checks.
- **No hand-written migrations**: Generate with `make migrate-create service=X name=Y` (Goose format); migrations live per-binary under `backend/cmd/{service}/migrations/` and must pass `make migrate-lint` (DDL only, own tables only; see [database migrations](docs/adr/2026-09-10-database-migrations.md))

### HTTP & Routing

- **No third-party routers**: Routes implement the `api.Controller` interface with `GroupedBy()`, `Middleware()`, and `Boot(*api.Mux)`. No gin, chi, echo, or gorilla/mux.
- **No raw JSON decoding**: Use `api.DecodeJSON(ctx, r, w, logger, &req)` in handlers, never `json.NewDecoder(r.Body).Decode(...)`.
- **No raw response writing**: Use `api.JSON(...)` and `api.ErrorResponse(...)`, never `w.WriteHeader(code)` or `http.Error(w, ...)` directly in handlers.
- **No raw HTTP clients**: Service-to-service HTTP calls must use a typed client in `internal/platform/clients/{service}/client.go` that embeds `httpclient.Base`. Never instantiate `http.Client{}` directly in feature or service code.

### Logging

- **No global loggers**: Inject `*logging.Logger` into structs; all log calls take `ctx context.Context` as first argument.
- **No stdlib log**: Never use `log`, `log/slog`, or `fmt.Print*` for logging. Use the injected `*logging.Logger`.

### Configuration

- **No secrets in YAML**: Secrets load via `os.Getenv` only; YAML configs use `yaml:"-"` for secret fields.
- **Config uses `config.LoadService[T]` / `config.Load[T]`**: Binaries load a typed config from `backend/cmd/{service}/config/base.yaml` (+ optional `{env}.yaml`, then the chart-rendered `/etc/kora/config/{module}.yaml`) via `MustLoadService[T]`; `APP_ENV` selects the environment. No raw viper, no raw yaml library imports outside `platform/config/`.

### Errors & Observability

- **Wrap errors with `%w`**: Always use `fmt.Errorf("context: %w", err)`, never `%s` for error wrapping.
- **Static span status descriptions**: a failed span is recorded with `observability.RecordFailure(span, err, sentinel)`, where `sentinel` is a package-level error that becomes the status description and `error.type`. Never pass `err.Error()` or `ctx.Err().Error()`; `err` carries the dynamic context.
- **No raw OTel in typed clients**: Platform clients in `internal/platform/clients/` must not import `go.opentelemetry.io/otel/codes` or `go.opentelemetry.io/otel/trace` directly; the `httpclient.Base` handles all span lifecycle.

### Code Structure

- **Cross-cutting code lives in `internal/platform/`**: Feature packages must not import each other. The egress gateway owns both `egressgw` and `credentials`, so the former may import the latter directly.
- **ADR before implementation**: Significant architectural decisions require an ADR in `docs/adr/` before code is written.

## Automated Enforcement

Lint and [architecture tests](backend/tests/architecture/boundaries_test.go) enforce the rules described in [rules/README.md](rules/README.md). Review whether consumer interfaces contain only the methods used. Do not add inline `//nolint` directives; exceptions are managed centrally via path-scoped exclusions in `.golangci.yml`.

**Tier 1: AST rules** (`rules/kora_rules.go`, enforced via `gocritic/ruleguard`):

| Rule                     | What it bans                                      |
| ------------------------ | ------------------------------------------------- |
| `spanSetStatusLocalErr`  | `span.SetStatus(_, err.Error())`                  |
| `spanSetStatusCtxErr`    | `span.SetStatus(_, ctx.Err().Error())`            |
| `spanSetStatusErrorDirect` | `span.SetStatus(<codes pkg alias>.Error, _)` outside `internal/platform/observability` (use `observability.RecordFailure`) |
| `spanAttrStringLocalErr` | `attribute.String(_, err.Error())`                |
| `spanAttrStringCtxErr`   | `attribute.String(_, ctx.Err().Error())`          |
| `spanAttrKeyVocabulary`  | a string literal as a span attribute key (use semconv or `internal/platform/observability`) |
| `noRawJsonDecodeRequest` | `json.NewDecoder(r.Body).Decode(...)` in handlers |
| `noFmtErrorfStringErr`   | `fmt.Errorf("...: %s", err)`                      |
| `noRawHttpClientLiteral` | `http.Client{...}` literal construction           |
| `noHttpErrorInHandler`   | `http.Error(w, ...)` in handlers                  |
| `noDirectWriteHeader`    | `w.WriteHeader(code)` in handlers                 |
| `noProductNameLiteral`   | a prose `kora`/`orbit` literal in a speaking package; the name comes from `internal/platform/brand` |
| `noPgxpoolInEventProducers` | `*pgxpool.Pool` in an event producer package (use `*storage.Pool`) |

**Tier 2: Import bans** (`depguard` in `.golangci.yml`):

| Rule                                   | What it bans                                                 |
| -------------------------------------- | ------------------------------------------------------------ |
| `no-stdlib-log`                        | `log`, `log/slog`                                            |
| `no-otel-span-mgmt-in-service-clients` | `otel/codes`, `otel/trace` inside typed clients              |
| `no-database-sql`                      | `database/sql`                                               |
| `no-raw-viper`                         | `github.com/spf13/viper`                                     |
| `no-raw-yaml`                          | `gopkg.in/yaml.v2`, `gopkg.in/yaml.v3`, `go.yaml.in/yaml/v3` |
| `no-third-party-routers`               | `gin`, `chi`, `echo`, `gorilla/mux`                          |

See `rules/README.md` for full rationale and exception policy.

## Code Organization

kora follows a **feature-based architecture** with the repository pattern for data access and a multi-binary deployment model. See the following documents for complete details:

- **[docs/code-organization.md](docs/code-organization.md)** - Complete directory structure and package organization
- **[docs/adr/2026-02-17-repository-pattern-and-code-organization.md](docs/adr/2026-02-17-repository-pattern-and-code-organization.md)** - Repository pattern and feature structure
- **[docs/adr/2026-03-19-multi-service-backend-deployment-structure.md](docs/adr/2026-03-19-multi-service-backend-deployment-structure.md)** - Multi-binary deployment model

### Key Principles

**Multi-binary deployment**: The backend compiles to multiple binaries under `backend/cmd/`. Each binary has its own `main.go` and `config/` directory. All binaries share the `backend/internal/platform/` layer.

| Binary                                                                                      | Path                     | Purpose                                                                                                                       |
| ------------------------------------------------------------------------------------------- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------------- |
| `identity`                                                                                  | `cmd/identity/`          | **Main control-plane API**: identity, sessions, PATs, tenant registry (port 8080)                                             |
| `inference-gateway`                                                                         | `cmd/inference-gateway/` | OpenAI/Anthropic-compatible LLM gateway (port 8081)                                                                           |
| `policy-service`                                                                            | `cmd/policy-service/`    | Authz data plane (PDP/PAP): grants, roles, OPA bundles (port 8083, authz API 8084)                                                            |
| `kora-agents`                                                                               | `cmd/kora-agents/`       | Agent control plane: runs, sessions, event streaming, k8s orchestration                                                       |
| `kora-triggers`                                                                             | `cmd/kora-triggers/`     | Triggers: webhook ingestion, trigger API, cron scheduler, manual fire (port 8097)                                             |
| `kora-events`                                                                               | `cmd/kora-events/`       | Event spine: relays the event outbox into the event log, serves the event API and streams (port 8099)                         |
| `skills-service`                                                                            | `cmd/skills-service/`    | Agent Skills: serves skill Marketplaces from GitHub repositories, cached in Redis (port 8098)                                 |
| `kora-slack-mcp`                                                                            | `cmd/kora-slack-mcp/`    | Slack MCP server for Slack integrations: Slack tools with the token of each call (port 8100)                                  |
| `migrate`                                                                                   | `cmd/migrate/`           | Schema migrations: embeds every service's migrations, runs as the chart's pre-install/pre-upgrade hook Job                    |
| `session-manager`                                                                           | `cmd/session-manager/`   | Per-tenant runner for the agent harness (Claude Code, Codex or OpenCode) over ACP (port 8090)                                 |
| `operator`                                                                                  | `cmd/operator/`          | Kubernetes operator: reconciles Tenant/Platform CRDs, injects sidecars, projects declared resources                           |
| `identity-proxy`                                                                            | `cmd/identity-proxy/`    | Envoy ext_proc sidecar: injects platform tokens into agent outbound calls                                                     |
| `sandbox-exec`, `kora-runtime-mcp`, `kora-shell`, `kora-session-runner`, `sandbox-mount`    | `cmd/*/`                 | Agent sandbox/exec stack (gRPC exec, MCP provisioning, shell shim, isolation wrapper, node agent for sandbox working folders) |
| `example`                                                                                   | `cmd/example/`           | Reference implementation (not production)                                                                                     |

> There is **no `cmd/kora`** binary; the main API is `cmd/identity`. See [docs/code-organization.md](docs/code-organization.md) for the complete map.

**Feature Ownership**: Each feature package (`internal/identity/`, `internal/agents/`, etc.) owns its complete stack:

- Repository interface (storage contract)
- PostgreSQL implementation
- Business logic (service layer)
- HTTP handlers
- Feature-specific types

**Platform Clients**: Service-to-service HTTP calls go through typed clients in `internal/platform/clients/{service}/client.go`. Each client embeds `httpclient.Base` which automatically handles W3C trace propagation, OTel span lifecycle, and structured logging. Feature packages never construct raw `http.Client` instances.

**Storage Infrastructure**: The `internal/platform/storage/` package provides database infrastructure (Postgres pool, Redis client, migrations) but never imports feature packages. Dependency flow is always: Features → Platform.

**"DDD-lite" Approach**: We use valuable Domain-Driven Design concepts (bounded contexts, repository pattern, ubiquitous language) while staying idiomatic to Go. We skip strict DDD ceremony (deep layering, aggregate roots, value objects) in favor of flat packages and explicit code.

**Standard Feature Structure**:

```
internal/{feature}/
├── repository.go    # Storage interface
├── postgres.go      # PostgreSQL implementation
├── service.go       # Business logic
├── handlers.go      # HTTP transport
└── models.go        # Feature-specific types
```

## Design Principles

When contributing code or architecture:

1. **Security First**: Every component designed with security as primary concern
2. **Identity-Driven**: All actions tied to verified identities
3. **Policy-Governed**: Policies enforced _before_ execution, not after
4. **Observable**: Complete visibility into agent behavior: distributed tracing, structured logging, log-trace correlation
5. **Extensible**: Pluggable integrations for models, tools, identity providers
6. **Production-Grade**: Built for enterprise reliability and scale
7. **Open Standards**: OPA for policy, OIDC/SPIFFE for identity, MCP for tools, OpenTelemetry for observability

## Security Guidelines

kora is infrastructure for autonomous agents. Security is not optional.

- **No secrets in code**: Use environment variables or secret management
- **Validate all inputs**: Especially from external agents or tools
- **Principle of least privilege**: Grant minimum necessary permissions
- **Audit everything**: All actions must emit events to the event spine
- **Identity verification**: Never trust, always verify
- **Policy-first**: Don't implement authorization logic in business code

See `SECURITY.md` for vulnerability reporting.

## Testing Strategy

This describes what the backend test suite **actually is today**, and (separately and clearly labelled) where it's headed.

**What exists today:**

- **Unit tests**: the bulk of coverage, table-driven, across packages. Run by `make test` (race + coverage) in CI and `make check-all`; `make check` runs those of the changed packages without `-race`. No cluster or database required.
- **Postgres-backed repository tests**: named `TestPostgres_*` and gated on `KORA_TEST_DB_URL`, so they skip when it is unset and `make check` never needs a database. They live beside the repository they exercise, including:

  | Package                | File                                                                                                                     | Covers                                                                                                                                                                                                                  |
  | ---------------------- | ------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `triggers`             | `postgres_test.go`, `events_postgres_test.go`, `event_triggers_postgres_test.go`, `sender_postgres_test.go`, `feedback_postgres_test.go`, `silent_postgres_test.go` | the durable queue (claim, reclaim, trim, drain, coalescing windows), delivery dedup and lineage, retention, the admission ceiling, declared source and trigger rows; events from source and trigger writes, auto-pause and a failed dispatch, and none from a refused write; event trigger CRUD, event delivery dedup and redelivery, a delivery rolled back with its fan-out, a savepoint per fire, a failed event dispatch joining the chain, and the consumer cursor; a source's integration, a delivery's sender columns, the matched person's display name held to the tenant and never the subject, and the sender on a failed fire's event; the `sender_user` filter across pages; the run view a run event writes on its starting and joined deliveries and due only on a change, the seed of a joined delivery, an origin capture that keeps runs seeded before it, the supersede of a group's older deliveries, and a feedback record that keeps a delivery due after a run change during its render and records one event per failure streak; the worker, the cron scheduler and the feedback sweep outlive a server that vanished, and a claim whose reply is lost is reclaimed once |
  | `agents`               | `drafts_postgres_test.go`, `run_attribution_postgres_test.go`, `run_page_postgres_test.go`, `run_queue_postgres_test.go`, `agent_types_postgres_test.go`, `agent_soft_delete_postgres_test.go`, `declared_postgres_test.go`, `graders_postgres_test.go`, `spine_postgres_test.go`, `agent_config_postgres_test.go`, `grading_postgres_test.go`, `grades_read_postgres_test.go`, `integrations_postgres_test.go`, `run_started_by_user_postgres_test.go`, `run_links_postgres_test.go`, `agent_bundles_postgres_test.go`, `silent_postgres_test.go` | draft CRUD and reap cutoff; run trigger attribution and message senders; keyset run pages and run stats; the run list's `created_by`, `trigger_kind` and `q` filters under each visibility rule, and the run stream's match agreeing with the list; the run scheduling queue (claim, release, reclaim), the claim held at the agent's total, starting runs per pod, the agent lock and the scaler's timed wait for it, and the idle runs left on agent StatefulSet pods that the cutover to pool pods ends; the `max_concurrent_runs` backfill and dual write; agent soft delete and claiming a deleted agent's runs; declared source columns; declared Grader upserts, versions stored once and kept on delete, and Grader events; terminate, run events committed with their state change, placed, resumed and summarized events, one event per run from a bulk update, trigger and agent chains, an ended run keeping its state, and agent and environment events; a run's `agent_config` set once when unset and replaced, with its `skills`, by the attempt that creates the session; grade jobs enqueued with a run's end, claims and leases, regrade selection and recompute, and the grading grant's model scopes; the Grader window and its statuses, a run's grade on the newest version, the Grader detail, and the runs grade filter; an integration's trigger and agent counts and its MCP server's fresh tools, each held to the tenant; a run's sender columns and the sender on its created event, and the `started_by_user` filter under each visibility rule; a person's display name held to the tenant and never the subject; a joined message's sender on its event while the run keeps its starter; the `q` search over the sender's and the matched person's names; run linking: runs that share an object join one link chain and each other's sources, a repository never links, chains merge into the oldest, a run's own source replaces an inherited one, inherited sources fill to 40 of 50 and an object past the cap still links, tenants stay apart, concurrent starts end in one chain, a failed link keeps the join's message and own sources, a run an event trigger starts joins the emitting run's chain, a reference links only an object the tenant already holds, marked inferred, and a pull request the egress gateway saw a run open links the run its webhook starts; a link chain's runs under the run list's scope, oldest first and capped, without deleted runs or other tenants, labelled from the chain's earliest live run; an agent's skill bundle slugs written, replaced, named in its updated event and removed with it; the run scheduler and the other background loops outlive a server that vanished, and a run claim whose reply is lost is reclaimed once |
  | `policyservice/grants` | `postgres_test.go`, `events_postgres_test.go` | scope purging across grants; grant events, and none from an update that changes nothing |
  | `policyservice/roles`  | `postgres_test.go`, `events_postgres_test.go` | scope purging across roles; crd rows: API refusal, rename and conflicts; role events, including a declared rename, preserved descriptions, stale description writes and description-only events |
  | `policyservice/tenantbudget` | `postgres_test.go`, `events_postgres_test.go` | a crd budget replaces an api budget, the API cannot write it, removing it leaves an api budget; tenant budget events, and none from an unchanged resync |
  | `policyservice/routes` | `postgres_test.go` | a route registration reports a change only when its routes or scopes differ, replaces the stored row, lists in service and tenant order, is deleted 5 minutes behind the newest renewal, and is kept when every renewal stops |
  | `inferencegw`          | `postgres_test.go`, `pricing_postgres_test.go`, `catalog_postgres_test.go`, `budget_events_test.go`, `silent_postgres_test.go` | the `agent_slug` backfill and write path, per-agent usage aggregates and their index; price overrides without a synced row, and discovered prices replacing a provider's synced rows atomically while keeping overrides; declared virtual model upserts, conflicts and API refusals; budget thresholds and exceeded budgets recorded once per period; the principal and delegator a run's latest usage row charged, and a person's display name, never their email; usage per person whose event started a run, without delegated agents, unmatched senders or other tenants, never named by the subject, and that person charged nothing; the pricing loops outlive a server that vanished |
  | `identity`             | `session_postgres_test.go`, `events_postgres_test.go`, `agent_registry_postgres_test.go`, `integration_link_postgres_test.go` | the tenant switch transaction: new session and refresh token commit with the revocation of the replaced ones, roll back together, refuse a replaced refresh token or session that is not live, and admit one of several concurrent switches or of a switch racing a refresh; sign-in, tenant switch, PAT and delegation events, and none from a refresh; a live agent slug per tenant, provisioning and deleting agents live and a deleted one not; integration account links: link, replace, conflict and unlink, concurrent links of one account, email matches, members and link counts, and the sweep of removed integrations |
  | `policyservice/api` | `silent_postgres_test.go` | the tenant budget sync outlives a server that vanished |
  | `skills`               | `bundles_postgres_test.go` | skill bundle CRUD with the skills in order, a taken slug, created, updated and deleted events and none from an unchanged update, a bundle rolled back with its event; declared bundles: API refusal, a declared put over an API bundle, the declared delete leaving an API bundle; bundle slugs held to the tenant |
  | `koraevents`           | `postgres_test.go`, `silent_postgres_test.go` | the relay: gapless `seq` under concurrent producers, a late-committing outbox row, a repeated id and malformed rows moved to `event_outbox_dead`; event reads, filters and search; whether a tenant still holds an event; the retention sweep of events and dead-letter rows; the relay and the hub outlive a server that vanished |
  | `platform/events`      | `events_test.go` | a publish joins the context transaction, and a repeated `PublishOnce` key records once |
  | `platform/storage`     | `transaction_test.go`, `session_lock_test.go`, `silent_postgres_test.go` | a nested `WithTransaction` joins its parent, and `Pool.Begin` inside a transaction opens a savepoint; a session lock is exclusive and is lost with its connection; a session lock, a try and a rollback end when the server vanishes without closing the connection |
  | `platform/declarative` | `events_postgres_test.go` | a declared apply failure records one event per generation |
  | `example`              | `postgres_test.go`                                                                                                       | the reference repository; gated on `KORA_EXAMPLE_TEST_DB_URL` instead, after applying `backend/cmd/example/migrations/*.sql` by hand. Its tables are outside the product schema                                        |

  Run them against the `kora_test` database on the local Postgres (`make test-postgres` creates it and applies the schema with `cmd/migrate` first):

  ```bash
  make test-postgres
  ```

  Reach for one whenever the behaviour lives in SQL rather than in Go. A mock can only agree with whatever its author believed the SQL did, which is exactly the assumption worth testing for a `FOR UPDATE SKIP LOCKED` queue or a window function deciding a ceiling. **CI does not run these**, so a change to that SQL still needs them run locally.

- **One integration suite**: `backend/tests/integration/policy/authz_test.go` (build tag `integration`): a live-cluster authz test run via `make test-integration`. It needs a full running cluster (`dev-cluster` + `cluster-platform` + `cluster-deploy` + `auth-device-k3d`) and is **not** run by CI or by `make check`.
- **No dedicated lint-rule unit tests**: custom `golangci-lint` rules are validated empirically via `make check`; no `analysistest` harness, to keep `backend/go.mod` lean.

Write tests alongside new code; unit tests are the default and must pass in CI.

## Implementation Principles

When implementing kora components:

- **Policy Evaluation**: Always evaluate policies before executing actions, not after
- **Event Emission**: Emit structured events for all significant actions and decisions
- **Credential Brokering**: Never expose raw credentials to agents; use scoped, temporary access
- **Identity Context**: Carry identity context through the entire execution chain via `context.Context`
- **Repository Pattern**: Define repository interfaces in feature packages, implement with PostgreSQL in the same package
- **A component takes the interface it calls, never the union**: a feature's full `Repository` exists for wiring, so `main.go` can construct one thing. It must not appear as a parameter type. Each component declares the narrowest interface listing exactly the methods it uses, next to the component, unexported. The Postgres implementation satisfies them without being told. See [the reference service](backend/internal/example/service.go) and [its binary wiring](backend/cmd/example/main.go).

  This is the difference between a 15-line fake and a 1,200-line one, and it is why test-support files grow without bound: a constructor that asks for a 56-method union forces every test that builds it to implement all 56, whatever the test is about. `internal/triggers/outcomes.go` is the worked example: it writes outcome rows and calls two of `DeliveryStore`'s twelve methods, so it declares those two.

  The pressure to take the union comes from a type that spans several concerns and therefore needs everything. When a component genuinely needs most of a union, that is the signal to split the component, not to widen the interface.

- **Feature Independence**: Features must not import each other; share only through `internal/platform/`
- **Idiomatic Go**: Favor simplicity, flat packages, and explicit code over deep abstraction hierarchies
- **Sentinel Errors**: Define package-level `var ErrXxx = errors.New("...")` rather than inline string errors; wrap with `%w`

See [repository-pattern-and-code-organization](docs/adr/2026-02-17-repository-pattern-and-code-organization.md) for detailed architectural patterns and the rationale behind our code organization approach.

## Frontend Development

All product JSX must use Hades (`@runkora/hades`). Raw HTML primitives are banned by ESLint with **zero escape hatches**. `eslint-disable` comments targeting any Hades rule are themselves a lint error (`local/no-hades-disable-comment`). Violations fail `pnpm lint`.

| Rule                                | What it bans                                                                                   | Use instead                                                                                                       |
| ----------------------------------- | ---------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `local/no-raw-layout-elements`      | `<div>`, `<section>`, `<aside>`, `<nav>`, `<header>`, `<footer>`, `<article>`, `<main>`        | `Stack`, `Grid`, or `Stack asChild`/`Grid asChild` for semantic elements                                          |
| `local/no-raw-html-text-tags`       | `<p>`, `<h1>`–`<h6>`                                                                           | `Text`, `Heading`                                                                                                 |
| `local/no-raw-inline-elements`      | `<span>`, `<strong>`, `<b>`, `<em>`, `<i>`, `<code>`, `<kbd>`, all other phrasing-content HTML | `Text`, `Text weight="heavy"`, `Code`                                                                             |
| `local/no-raw-interactive-elements` | `<button>`                                                                                     | `Button`                                                                                                          |
| `local/no-hades-classname`          | `className` on any Hades component                                                             | Use the component's own props                                                                                     |
| `local/no-direct-lucide-import`     | `import { X } from 'lucide-react'` in `src/app/**` or `src/components/**`                      | `<Icon name="…" />`: **no escape hatch**. Add icons to `src/packages/hades/src/components/icon/registry.ts` only. |
| `local/no-hades-disable-comment`    | Any `eslint-disable` targeting a Hades rule                                                    | There is no escape hatch; use the correct Hades component                                                         |
| `local/no-product-name-literal`     | The whole word `kora` or `orbit` in a string, template literal or JSX text, unless joined through `-`, `_`, `.` or `/` (`orbit.io`, `kora-base` pass) | `useBrand().productName` (client) or `getBrand()` from `@runkora/server/theme` (server). Mock data, tests and stories are excluded. |

**Common HTML → Hades replacements:**

| Raw HTML                                              | Hades replacement                                                             |
| ----------------------------------------------------- | ----------------------------------------------------------------------------- |
| `<div className="flex flex-col gap-4">`               | `<Stack gap="comfortable">`                                                   |
| `<div className="flex flex-row gap-2">`               | `<Stack direction="horizontal" gap="snug">`                                   |
| `<div className="grid grid-cols-3 gap-4">`            | `<Grid cols={3} gap="comfortable">`                                           |
| `<div className="flex items-center justify-between">` | `<Stack direction="horizontal" align="center" justify="between">`             |
| `<section>`                                           | `<Section>`                                                                   |
| `<section className="flex flex-col gap-8 p-6">`       | `<Stack asChild gap="relaxed"><section>…</section></Stack>`                   |
| `<aside className="grid grid-cols-2">`                | `<Grid asChild cols={2}><aside>…</aside></Grid>`                              |
| `<button onClick={fn}>label</button>`                 | `<Button onClick={fn}>label</Button>`                                         |
| `<h1>…</h1>`                                          | `<Heading variant="title">…</Heading>`                                        |
| `<h2>…</h2>`                                          | `<Heading variant="section">…</Heading>`                                      |
| `<p>Body copy</p>`                                    | `<Text>Body copy</Text>`                                                      |
| `<p className="text-sm text-muted">…</p>`             | `<Text size="supporting" color="muted">…</Text>`                              |
| `<span>Label</span>`                                  | `<Text as="span" size="supporting">Label</Text>` (inline) or `<Text>` (block) |
| `<strong>…</strong>` / `<b>…</b>`                     | `<Text weight="heavy">…</Text>`                                               |
| `<code>value</code>`                                  | `<Code>value</Code>` (prose) or `<Text mono>` (standalone technical value)    |
| `import { X } from 'lucide-react'`                    | `<Icon name="…" />`                                                           |

**Missing Hades component:** If no Hades component covers the use case:

1. Do not write the raw element, or `pnpm lint` will fail.
2. Write a short proposal: element needed, suggested name and minimal API, Radix/ShadCN base if one exists.
3. Wait for approval from a human engineer before writing any code in `src/packages/hades/`.
4. Once approved: implement with `cva` + `cn`, `React.forwardRef`, `.displayName`, `data-slot`. Base on ShadCN/Radix where available. Export from `src/packages/hades/src/index.ts`.
5. Replace the raw element across the codebase.

**Component placement (three-tier model):**

| Tier  | Name             | Filesystem                                   | Import                                  | Storybook prefix                                                        |
| ----- | ---------------- | -------------------------------------------- | --------------------------------------- | ----------------------------------------------------------------------- |
| **1** | Hades            | `src/packages/hades/src/components/`         | `import { X } from '@runkora/hades'`    | `Hades/Atoms/`, `Hades/Molecules/`, `Hades/Layout/`, `Hades/Organisms/` |
| **2** | App-level shared | `src/components/`                            | `import { X } from '@runkora/components'` | `App/Atoms/`, `App/Molecules/`, `App/Organisms/`                        |
| **3** | Feature-scoped   | `src/app/(dashboard)/[feature]/_components/` | relative import                         | n/a                                                                     |

Apply this decision tree in order, stop at the first match, never pre-generalise:

1. Used by exactly one file → keep inline. Extract only if the host file exceeds ~300 lines of JSX.
2. All consumers are within the same feature area → **Tier 3**: `src/app/(dashboard)/[feature]/_components/`, relative import.
3. Consumers span two or more feature areas **and** no kora domain knowledge (no status tokens, principal types, model/provider names, or permission vocabulary) → **Tier 1 (Hades)**. Requires human approval before any Hades modification.
4. Consumers span two or more feature areas **and** kora-domain-aware → **Tier 2**: `src/components/`, export from `src/components/index.ts`.

Every extracted component file must open with a `@tier` JSDoc comment:

```ts
/** @tier 1 — Zero kora domain knowledge. Could be extracted to a standalone library. */

/** @tier 2 — kora-domain-aware: uses kora status tokens. Used by: agents, model-gateway. */

/** @tier 3 — model-gateway-scoped. Promote to src/components/ if a second feature needs this. */
```

Promoting Tier 3 → 2 → 1 is easy; splitting an over-generalised component is hard. Always start at the most specific tier.

All `src/` filenames must be kebab-case. Files in `src/app/**` that import React client hooks need `"use client"` as the first line; files in `src/server/**` and Route Handlers need `import "server-only"` as the very first import. Before marking any frontend task complete: `cd frontend && pnpm lint && pnpm tsc --noEmit`; both must pass with zero errors.

**Reference docs:** [`frontend/docs/reference/component-placement.md`](frontend/docs/reference/component-placement.md) (full Hades component inventory, Storybook conventions, authoring rules) · [`frontend/docs/reference/app-components.md`](frontend/docs/reference/app-components.md) (Tier 2 component API: StatusBadge, RunStateIcon, StarterMark, StatTile) · [`frontend/docs/reference/hades-design-system.md`](frontend/docs/reference/hades-design-system.md) (full Hades usage, props, examples, verification checklist) · [`frontend/docs/golden-paths/frontend-state-pattern.md`](frontend/docs/golden-paths/frontend-state-pattern.md) (fetching, caching, reactive state) · [`frontend/docs/golden-paths/table-layout.md`](frontend/docs/golden-paths/table-layout.md) (column sizing, truncation and list clamping for tables)

## Getting Help

- **Architecture questions**: Open a discussion or issue referencing the relevant ADR
- **Security concerns**: See `SECURITY.md` for private reporting
- **General questions**: Use GitHub Discussions

## License

kora is licensed under Apache License 2.0. All contributions must be compatible with this license.

---

**Remember**: kora is the control plane underneath production agentic systems. Every change should answer one or more of: _Who is this agent? What can it access? How does it connect?_, and never weaken the others.
