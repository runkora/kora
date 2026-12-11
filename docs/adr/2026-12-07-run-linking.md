# Run Linking

**Status:** Accepted  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Run Linking PRD](../prd/run-linking.md). Runs that work on the same outside object join one chain in a tenant, every run in a chain carries the sources of the others, and triggers and runs emit their sources as telemetry.

---

## Context

A run records the sources its own trigger delivery carries ([Run Sources](2026-11-07-run-sources.md)). Runs started by separate deliveries have no relation, and kora does not record what a run creates. The PRD fixes the product rules PD1 to PD9. This ADR decides the technical design.

The code the decision rests on:

*   **Source storage:** `runs.sources` is an unindexed JSONB array deduplicated by URL and capped at 50 in SQL. `AppendRunSources` in `backend/internal/agents/postgres.go` filters on the run id and not on the tenant.
*   **Start and join:** `CreateRun` inserts the run and publishes `agents.run.created.v1` in one transaction. A join stores the message and publishes `agents.run.message_received.v1` in one transaction and then appends the delivery's sources outside it. A failed append is logged and the message still succeeds. The pool is a `*storage.Pool`, and `Begin` inside a context transaction opens a savepoint.
*   **Writers:** Only a SERVICE principal may send sources (`authorizeRunSources` in `backend/internal/agents/run_sources.go`).
*   **Source computation:** `kora-triggers` computes sources once per matched webhook or chat delivery into the reserved field `meta.source_links` (`backend/internal/triggers/source_links.go`). Event, scheduled and manual fires send none. Each adapter returns a URL and a label with no typed identifier.
*   **Providers:** `kora-triggers` imports every provider package, and `kora-agents` imports `platform/integrations` with no provider package. The Alertmanager and generic adapters live in `backend/internal/triggers`.
*   **GitHub branch link:** The GitHub adapter builds the branch link from the base `repository.html_url` and `head.ref` (`backend/internal/platform/integrations/github/links.go`). The link is wrong for a pull request from a fork.
*   **Jira keys:** The Atlassian adapter links an issue key that matches `^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`.
*   **Egress gateway:** The egress gateway holds no Postgres connection. It holds a typed `agentsclient` with a SYSTEM token of its own (`backend/cmd/egress-gateway/main.go`). The run id of an egress call comes from the verified `run_id` claim of the per-run sandbox token. The proxy's `ModifyResponse` already buffers `git-receive-pack` reports up to 1 MiB and skips encoded responses (`backend/internal/egressgw/gitpush.go`).
*   **Pull request creation:** `gh pr create` sends a GraphQL `createPullRequest` mutation whose response selects `id` and `url`. The `githubapp` adapter already parses GraphQL bodies for classification (`backend/internal/credentials/adapters/githubapp/graphql.go`). GitLab connections use the `apikey` adapter. The projected `credentials.Connection` carries the Integration name and no provider.
*   **MCP tool calls:** The tool gateway calls MCP upstreams directly and uses the egress gateway only to mint tokens. MCP tool calls do not pass the egress gateway.
*   **Event chain:** "Chain" already names the event chain of `runs.caused_by`, `chain_depth` and `GET /internal/runs/{id}/chain`. The event consumer's `eventHead` reads `koraactingrun` and not `korarun` (`backend/internal/triggers/service_event.go`).
*   **Telemetry:** `RunPayload` carries no sources (`backend/internal/platform/events/payloads.go`). The trigger dispatch span carries only `kora.trigger.id` and `kora.trigger.delivery.id`. The semconv version the repository imports (`v1.43.0`) exports the `vcs.*` keys at release candidate stability. No span-metric dimension config exists in `charts/` or `deploy/`.

### The Three Questions

*   **Who is this agent?** Sources stay an audit record of why a run exists. Only a SERVICE principal writes a client source. Only `kora-agents` writes a source's origin and the run it came from. The egress gateway takes the run from the verified sandbox token, and an event trigger takes the emitting run from the event envelope. No identity, policy or credential decision reads a link.
*   **What can it access?** Agents gain no access. A person sees the URL and label of an inherited source from a run they cannot open (PD6). The `from_run` field exposes an opaque run id.
*   **How does it connect?** The egress gateway reads upstream responses on the path it already proxies. It changes no request, response, credential or decision, and it reports through a `kora-agents` route that only the egress gateway may call.

### Goals

*   Give each outside object one tenant-wide key that a webhook payload, a git push and a pull request creation all produce.
*   Relate runs through the objects they hold and keep the relation when a run's source list is full.
*   Propagate sources both ways along a chain, including onto finished runs, within the cap.
*   Record each source's origin and the run it came from.
*   Carry sources on spine events and spans.

### Non-Goals

*   The PRD non-goals: agent context, a chain view, a source filter, cross-tenant links, removing an inferred link and provider API calls. [Run Chain View](2026-12-11-run-chain-view.md) lifts the chain view non-goal.
*   Observing objects that MCP tool calls create. A later change can report from the tool gateway once the route admits it.
*   Linking a run that an agent starts directly from its acting run. Only a run started by an event trigger joins the emitting run's chain (PD8).

---

## Decision Drivers

*   The key must be computable from a webhook payload, a git push URL and a pull request creation response. Names are the only identifiers all three carry.
*   A source dropped by the 50-source cap must not drop its link.
*   A link failure must never fail a run start, a join or an agent's outbound request.
*   Matching rules belong to the integration that owns the object (PD7). `kora-agents` must not load provider packages.
*   The egress gateway is internet-facing and must not gain database credentials.
*   Span attributes follow OpenTelemetry `vcs.*` where a key exists (US-002).

---

## Considered Options

### T1: Object Key

*   **T1-A (chosen):** A typed `integrations.Object{Provider, Instance, Kind, Path, Ref, ExternalID, Linkable}` with the canonical key `<provider>:<instance>/<path>`. Each provider package owns its constructors, and the egress gateway and `kora-triggers` build identical keys. `Ref` holds the short reference matched in text (`KORA-12`). `ExternalID` holds a stable provider id when the payload has one and is never part of the key. A repository object and a default-branch object are recorded with `Linkable` false and never join or merge chains.
*   **T1-B (rejected):** A normalized canonical URL as the key. The git push path has a remote URL and no web URL. A branch URL that contains `/` is ambiguous with a tree path, and the key carries no typed fields for telemetry.
*   **T1-C (rejected):** Provider numeric ids such as the repository id and the issue id. The git push path and a text reference carry no numeric id, and fetching one needs a provider API call (a PRD non-goal).

The keys are:

*   **GitHub pull request or issue:** `github:github.com/acme/api#12`. Host, owner and repository are lowercased and `.git` is stripped. `api.github.com` maps to `github.com`, and a GHES `/api/v3` host maps to its web host.
*   **GitHub branch:** `github:github.com/acme/api@feature/x`. The repository is the head repository of a pull request, and the ref keeps its case without `refs/heads/`.
*   **GitHub repository:** `github:github.com/acme/api` with `Linkable` false.
*   **GitLab merge request, issue and branch:** `gitlab:gitlab.com/group/proj!12`, `gitlab:gitlab.com/group/proj#12` and `gitlab:gitlab.com/group/proj@feature/x`.
*   **Jira issue:** `atlassian:acme.atlassian.net/KORA-12` with the key uppercased and `issue.id` in `ExternalID`.
*   **Plane work item:** `plane:<workspace host>/<workspace slug>/<work item id>` with `Ref` set to `IDENT-seq` when identity resolves the project identifier.
*   **Slack thread:** `slack:<team id>/<channel id>/<thread ts>`.
*   **Alertmanager group:** `alertmanager:<externalURL host>/<sha256 of groupKey>`.

A name-based key breaks on a repository rename or a Jira rekey. `ExternalID` is kept for a later fix.

### T2: Storage and Chain Model

*   **T2-A (chosen):** `kora-agents` owns three additions. `run_objects(tenant_id, object_key, run_id, provider, kind, ref, linkable, origin, created_at)` indexes each object a run holds, with a partial index on `(tenant_id, provider, ref)`. `run_link_chains(id, tenant_id, merged_into, created_at)` holds the chains, and `runs.link_chain_id` places a run in one. The code name is "link chain" to keep it apart from the event chain. A link takes `pg_advisory_xact_lock` on the tenant, inserts the run's objects, collects the chains of every run that holds one of the run's linkable keys, and merges them into the oldest. A merge rewrites `link_chain_id` on the losing chains' runs and sets their `merged_into`. A lone run stays unchained until a second run shares a key.
*   **T2-B (rejected):** A graph of `run_objects` with the chain computed at read time by a recursive query. PD4 and PD5 store inherited sources on every run, and the component must still be computed at link time. The recursive query grows with the chain on every link and read, and the chain has no stable id for telemetry.
*   **T2-C (rejected):** Typed run-to-run edges. Finding the other run still needs the object index. The edge count grows with the square of the chain size, and PD3 applies inferred links without tiers.
*   **Per-object locks (rejected):** Advisory locks on sorted object key hashes followed by `FOR UPDATE` on the chain rows raise throughput. They add code and a lock-ordering argument. Trigger starts per tenant are few, and the tenant lock is enough until it shows contention.

### T3: Propagation

*   **T3-A (chosen):** `CreateRun` and `AppendRunMessage` record the run's own sources and objects in their existing transaction and link the run under a savepoint. A failed savepoint is logged and recorded on the span, and the start or join still commits with the run's own sources. Propagation reads the chain's runs under row locks. A run that joins a chain or merges chains gives every run in it the others' non-inherited sources. A run that stays in its chain adds only its new sources to the others. The join's source append moves into the message transaction and gains a tenant predicate.
*   **T3-B (fallback):** A `run_link_jobs` table written in the start or join transaction and drained by a `FOR UPDATE SKIP LOCKED` worker. It keeps start latency flat and retries failures. It adds a table, a worker, a reaper and metrics, and `agents.run.created.v1` cannot carry inherited sources. T3-B replaces T3-A if the p99 of the `agents.LinkRun` span shows link latency on the start path.
*   **T3-C (rejected):** A synchronous link for the new run and a job for back-propagation. It carries the code of both mechanisms.

### T4: Reference Matching

*   **T4-A (chosen):** `kora-triggers` extracts references at ingest. The source's integration returns the text fields it offers through `ReferenceText` (branch names and pull or merge request titles). Every registered `Referencer` finds references to its own objects in those fields. `kora-triggers` sends at most 10 `references` with the sources. `kora-agents` accepts a reference only when `run_objects` already holds that provider and ref in the tenant, inside the link lock (PD2). A run that holds the object alone qualifies, and a reference to an object no run holds starts nothing. It records the held object as inferred and links at most 3 new objects for one request and takes them in the order of the references. The v1 referencers are Atlassian and Plane. A reference carries no instance. A key held on two Jira sites, or as both a Jira key and a Plane key, links every holder (PD3).
*   **T4-B (rejected):** `kora-agents` runs the matchers on raw text fields. `kora-agents` would load every provider package, and integration code would run in the run control plane.
*   **T4-C (rejected):** `kora-triggers` matches and asks `kora-agents` which refs it holds before the start. A link can race the check, every delivery pays an extra call, and PD2 is enforced outside the owner of the state.

### T5: Observing Created Objects

*   **T5-A (chosen):** The egress gateway parses created objects from responses it already proxies and reports them through the typed client to `POST /internal/runs/{id}/objects` on `kora-agents`, a route only the egress gateway may call. It parses a created branch from a `git-receive-pack` command with a zero old object id and an `ok` report, a GitHub pull request from a REST `POST /repos/{owner}/{repo}/pulls` or a GraphQL `createPullRequest` response, and a GitLab merge request from `POST /api/v4/projects/{id}/merge_requests`. The agent writes the GraphQL document. A GraphQL pull request is recorded only from a single mutation whose root field is an unaliased `createPullRequest` selecting an unaliased `pullRequest.url`, with no errors in the response. A pull request or merge request is recorded only on the host the request went to, and a REST pull request only in the repository the path names. A head branch links only when the response shows it is not the default branch. A GitLab merge request's response does not show the project's default branch, and its source branch never links. It decompresses a gzip response from its own copy. The operator projects the provider of a connection's Integration into the connection registry, and the gateway uses it to tell a GitLab push from a GitHub push. A bounded queue drained by a worker sends each report with 3 tries. A full queue or a final failure drops the report and logs it. Updated refs are not recorded: the gateway does not know the default branch, and a push to `main` must never link. The run id comes from the verified per-run sandbox token, and a call without one reports nothing. `kora-agents` checks the run's tenant and links the objects as observed.
*   **T5-B (rejected):** The gateway publishes a spine event through `event_outbox`. The internet-facing gateway would gain Postgres credentials, and `kora-agents` runs no spine consumer.
*   **T5-C (rejected):** `kora-agents` parses `tool_use` and `tool_result` run events. They are truncated text the agent produces, and an agent could assert links.

### T6: Telemetry

*   **T6-A (chosen):** Semconv `vcs.*` keys describe one primary pull request, merge request or branch object per span: `vcs.provider.name`, `vcs.repository.url.full`, `vcs.owner.name`, `vcs.repository.name`, `vcs.ref.head.name` and `vcs.change.id`. `kora.source.keys` and `kora.source.providers` list every source on the span, with at most 10 keys. `kora.issue.key` holds the ref of the primary issue object, `kora.source.origin` the origin on a link span, and `kora.run.link_chain.id` the chain. The keys go on `triggers.Worker.dispatch`, `agents.StartRun`, `agents.SendMessage` and a new child span `agents.LinkRun`. They are span attributes only and must never become span-metric dimensions or Prometheus labels.
*   **T6-B (rejected):** `kora.*` keys only. US-002 asks for `vcs.*` keys where a convention exists.
*   **T6-C (rejected):** One span event per source. Span events are weaker in TraceQL and add data to every span.

The `vcs.*` keys are release candidates and may be renamed by a later semconv version.

`RunPayload` gains `sources`, `link_chain_id`, `message_sources` and `link`. `agents.run.created.v1` and `agents.run.linked.v1` carry the run's sources after linking, and other run events carry the chain id and no sources. `agents.run.message_received.v1` carries the delivery's own sources in `message_sources`. A new `agents.run.linked.v1` records each link operation for the run that linked. Its `link` field holds `chain_id`, `merged_chain_ids` and the `objects` with their origin. Runs that only gained inherited sources get no event. A CloudEvents-style `korachain` envelope extension was rejected: a chain id changes on a merge, and the payload field with `merged_into` resolves an old id.

### T7: Event-Triggered Runs

*   **T7-A (chosen):** `eventHead` reads `korarun`. The emitting run is `korarun` when the event has one. An agent caller names its acting run itself. `koraactingrun` is used only for an event with no `korarun` and an AGENT principal, and `kora-triggers` sends that agent as `link_run_agent`. `kora-triggers` sends the emitting run as `link_run_id` on the start and join requests. `kora-agents` accepts it only from a SERVICE principal that also sets `caused_by`. It ignores a run in another tenant, a run of another agent than `link_run_agent`, and the run being joined, and passes the rest to `LinkRun` as a chain to join. If the emitting run has no chain, one is created for both runs.
*   **T7-B (rejected):** `kora-agents` resolves the emitter from `caused_by`. `caused_by` is an event id, and resolving it needs a call to `kora-events` on every event-triggered start.
*   **T7-C (rejected):** `kora-triggers` forwards the emitter's sources as direct sources. The run gains no chain membership, the sources are mislabeled as direct, and later propagation misses the run.

---

## Decision

**Chosen Options:** T1-A, T2-A, T3-A, T4-A, T5-A, T6-A and T7-A.

### Source Shape

`RunSource` in Go, in the typed client and in TypeScript gains three optional fields:

*   `object`: the object key, kind, ref, linkable flag and external id.
*   `origin`: `direct`, `observed`, `inferred` or `inherited`. An empty origin reads as `direct`, and `observed` marks an object the egress gateway saw the run create.
*   `from_run`: the run whose own source an inherited source copies.

The source kinds gain `issue`, `thread` and `link`. An inherited `trigger` source takes the kind of its object. `kora-agents` refuses a client request whose source sets `origin` or `from_run`, and the SERVICE-only rule for client sources stays.

### Merge Rules

*   A run deduplicates its sources by object key when present and by URL otherwise.
*   On a conflict, a higher origin replaces a lower one in place: `direct`, then `observed`, then `inferred`, then `inherited`.
*   A run keeps at most 50 sources (PD9). Inherited sources append only while the run holds fewer than 40. The last 10 slots stay free for the run's own joins and observations. `run_objects` keeps every object beyond the cap.
*   An inherited source copies only another run's non-inherited sources.

### Integration Interface

`backend/internal/platform/integrations` gains `Object`, `ObjectKind`, `ObjectLinker`, `ReferenceText` and `Referencer`. `ObjectLinker` replaces `SourceLinks` in every adapter. The Alertmanager and generic adapters in `kora-triggers` implement `ObjectLinker` too, and a generic link names no object. An integration that defines no `Referencer` still records its exact objects (US-003).

### Rationale

`run_objects` is what lets every other decision hold. It keeps links when the source list is full, gives PD2 an indexed lookup inside the link lock, and gives the egress route and event triggers one write path.

---

## Consequences

### Positive

*   Every run in a chain shows the chain's sources with their origin, including finished runs.
*   An operator can find traces by object key or by `vcs.*` attributes.
*   `agents.run.linked.v1` lets an event trigger fire on a link.
*   Pull requests from forks link to the head branch.

### Negative

*   The tenant advisory lock serializes linking in a tenant for the length of the start or join transaction.
*   Start and join latency grows with the chain size.
*   A wrong inferred link merges two chains until a split exists. `run_objects.origin` keeps the evidence for a later split.
*   An inherited label is a snapshot.
*   A gateway restart loses queued reports, and a `kora-agents` outage longer than the retries loses links.
*   Objects created through MCP tool calls are not observed.
*   The first push into an empty repository creates its default branch with a zero old object id. The gateway records that branch as linkable. This is an accepted risk: only another observed creation of the same branch can link to it.

### Neutral

*   `kora-agents` gains two migrations with DDL only and no backfill. Old runs have no chain and join one on their first link.
*   `kora-triggers`, `kora-events` and the egress gateway gain no migration.
*   Objects with no `Ref` are matched only by their exact key.

---

## Related Decisions

*   [Run Sources](2026-11-07-run-sources.md): amended by this ADR.
*   [Event Spine](2026-11-06-event-spine.md): `RunPayload` fields and the new event type.
*   [JIT Credential Brokering via a Per-Tenant Egress Gateway](2026-06-06-jit-credential-brokering-egress-gateway.md): the gateway observes created objects.
*   [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md)
*   [Trigger Routing](2026-10-19-trigger-routing.md)
*   [One Trace per Run](2026-10-31-one-trace-per-run.md)
*   [Agent Attribution on Spans](2026-11-03-agent-attribution-on-spans.md)
*   [Generic Webhook Attribution](2026-11-23-generic-webhook-attribution.md)

---

## References

*   [OpenTelemetry VCS attributes](https://opentelemetry.io/docs/specs/semconv/registry/attributes/vcs/)
*   [Jira: reference issues in your development work](https://support.atlassian.com/jira-software-cloud/docs/reference-issues-in-your-development-work/)

**Last Updated:** 2026-12-07
