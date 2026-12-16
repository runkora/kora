# Skill Bundles

**Status:** Accepted  
**Date:** 2026-11-26  
**Deciders:** Justin Wilkin  
**Technical Story:** [Skill Bundles PRD](../prd/skill-bundles.md). Group skills from any of a tenant's Marketplaces into bundles, assign bundles to agents, and start every run with the skills of its agent's bundles.

---

## Context

A skill bundle is a tenant resource that lists skills by Marketplace slug and folder path. The PRD defines bundles, their assignment to agents and the views. This ADR decides where bundles are stored, how an agent references them, how skills-service serves skill content to many run starts at once, how skills reach the harness, and what a run records.

The code that bundles build on has these properties:

*   skills-service has no database. It serves Marketplaces from GitHub and caches them in Redis (`backend/internal/skills/`). The [Agent Skills ADR](2026-08-17-agent-skills.md) lists "skills-service gains no database" among its decision drivers.
*   The cache keys are built by `cacheKey` in `backend/internal/skills/cache.go`:
    *   `skills:{tenant}:{slug}:list` holds one `skillList` per Marketplace with every `SKILL.md` body (up to `skillMdBytesPerMarketplace`, 8 MiB) and every file list. It is kept for two `cacheTTL` periods of 12 hours.
    *   `skills:{tenant}:{slug}:file:{sha}:{path}` holds one supporting file. `skills:{tenant}:{slug}:filebytes:{sha}` counts the bytes cached per commit against `fileCacheBytesPerMarketplace` (32 MiB). A file over the budget is served and not cached.
*   `Service.list` (`backend/internal/skills/service.go`) reads and decodes the whole `skillList` on every call. `ListMarketplaces`, `ListSkills`, `GetSkill` and `GetSkillFile` all call it. `detached` shares one crawl or one file fetch across concurrent callers through `singleflight`. It does not share the list read.
*   The crawler resolves the ref, reads the recursive tree, then reads each `SKILL.md` with `GetRawContent` (`backend/internal/platform/clients/github/client.go`) at up to `perCrawlFetches` (10) per crawl and `globalFetches` (50) per replica. Supporting files are read one at a time on first request.
*   The chart runs one skills-service replica with no disruption budget (`skillsService` in `charts/kora/values.yaml`).
*   skills-service authorizes every route with `skills:read` and a tenant-scoped platform token (`backend/internal/skills/handlers.go`). kora-agents does not call skills-service today.
*   An agent is a row in `agent_types` (`backend/internal/agents/models.go`). Environments are assigned through the `agent_environments` join table. The declared `Agent` (`backend/internal/platform/declarative/v1alpha1/types.go`) is applied by `AgentApplier.Apply` (`backend/internal/agents/declared_appliers.go`) through the same `CreateAgentType` and `UpdateAgentType` service methods as the API. Neither has a skills field.
*   `agentConfigDigest` (`backend/internal/agents/agent_config.go`) hashes the run's agent configuration into `runs.agent_config`, and grades copy the digest. Its `Skills` field is hard-coded to an empty list.
*   `startClaimed` (`backend/internal/agents/run_scheduler.go`) computes the digest and calls `CreateSession` with `sessionRequest`. `CreateSessionRequest` (`backend/internal/platform/clients/sessionmanager/client.go`) carries no files.
*   session-manager calls each harness profile's `Prepare(workDir)` before every start (`backend/internal/agents/sessionmanager/acp_profile.go`). `writeClaudeUserSettings` and `writeCodexHome` write config through `os.OpenRoot`. OpenCode's HOME and `XDG_CONFIG_HOME` point to the run's `ConfigDir`, a folder that Landlock makes read-only to the agent (`backend/internal/agents/sandbox/runfs/runfs.go`, `backend/cmd/kora-session-runner/main.go`). No harness profile references a skills directory.
*   The harness starts in `/workspaces/<run>`. The agent provisions its sandbox during the run and clones repositories into `/workspaces/<run>/sandbox/<repo>`. Every command it runs goes through kora-shell to `sandbox-exec` in the sandbox. The sandbox mounts subPaths of the workspaces volume at the same paths as the agent pod (`backend/internal/agents/k8s.go`), and ConfigDir is not among them.
*   Each harness loads skills from folders of `<name>/SKILL.md`:
    *   Claude Code reads `.claude/skills` in its working folder and in each ACP `additionalDirectories` entry, and watches them for new skills. It also loads a `.claude/skills` folder above a file its Read tool opens.
    *   Codex reads `.agents/skills` from its working folder up to the git root and in each `additionalDirectories` entry. The model's skill list is fixed when the session starts.
    *   OpenCode reads `.claude/skills` and `.agents/skills` from its working folder up to the git root, its home skill folders and the `skills.paths` setting. It reads them once per working folder.
    *   None of them reads skills below its working folder.
*   `NewSessionRequest`, `ResumeSessionRequest` and `LoadSessionRequest` in acp-go-sdk v0.13.5 have `AdditionalDirectories`. `acp_runner.go` sends only `Cwd`, `McpServers` and `Meta`.
*   Agents read and edit repository files through commands. Claude Code's Read tool does not open them.

Skill content in kora is held per tenant. No key, lock, blob, index or store is shared between tenants, and no content is deduplicated across tenants, even when two tenants register the same public repository. GitHub is the source of truth. Every copy kora holds (Redis, a replica's memory, session-manager's store) is a cache that is rebuilt from GitHub with the tenant's own credential.

This touches **What can it access?** A skill is instructions and files. It grants no permission, and every action it leads to goes through the agent's existing policy, scopes and sandbox. A bundle can reference only its own tenant's Marketplaces. Bundle skills are read-only to the agent in the agent pod and in the sandbox. It touches **How does it connect?** kora-agents reads skill manifests from skills-service over the mesh as a system caller, and session-manager reads skill files with the agent's platform token (Decision 5). The agent never holds a Marketplace credential and never contacts GitHub. **Who is this agent?** is unchanged.

### Goals

*   Store bundles once per tenant, editable in the dashboard and declarable through GitOps.
*   Assign several bundles to an agent and deliver each distinct skill once per run.
*   Serve run starts from Redis and the session-manager store, with no GitHub call while the Marketplace commit is unchanged. Refill a lost cache with one GitHub download per Marketplace commit.
*   Record on each run the skills it started with and the commit of each.
*   Make the skills of a repository the agent clones available to every harness from the clone onward.

### Non-Goals

*   Refreshing on a GitHub push. A Marketplace change reaches runs within one check interval.
*   A durable copy of skill content outside GitHub. Redis, replica memory and the session-manager store are caches.
*   Sharing or deduplicating skill content between tenants.
*   Keeping Redis itself available through node churn. This ADR assumes Redis can lose every key at any time.
*   Pinning a skill to a commit, bundle versions and bundle history (see the PRD).

---

## Considered Options

### Decision 1: Bundle Storage

**Context:** A bundle is written from the dashboard or declared as a resource. Agents reference it, and skills-service resolves its skills.

*   **Option A (chosen):** skills-service gains a Postgres database with a `skill_bundles` table. A `SkillBundle` CRD is projected into the same table through the declared-resources path.
*   **Option B (rejected):** kora-agents stores bundles beside agents. The bundle API and its scope would sit apart from the catalog it references, and every bundle write would call skills-service to check the skills.
*   **Option C (rejected):** The operator aggregates `SkillBundle` resources into a ConfigMap like Marketplaces. The dashboard could not create or edit a bundle.

**Decision:** skills-service gains a `*storage.DB` and migrations under `backend/cmd/skills-service/migrations/`, and this amends the Agent Skills ADR. The table:

```sql
CREATE TABLE skill_bundles (
    id                  UUID PRIMARY KEY,
    tenant_id           TEXT NOT NULL,
    slug                TEXT NOT NULL,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    skills              JSONB NOT NULL,
    source              TEXT NOT NULL DEFAULT 'api' CHECK (source IN ('api', 'crd')),
    resource_uid        TEXT,
    resource_generation BIGINT NOT NULL DEFAULT 0,
    repository          TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);
```

`skills` is an ordered list of `{marketplace, path}` keys with no duplicates. A bundle holds at least one skill. The source columns match the declared columns on `agent_types`, and a `crd` row refuses API writes.

`SkillBundleSpec` has `name`, `description` and `skills` (`listType=map` keyed by `marketplace` and `path`). `metadata.name` is the slug. The operator registers a `skillbundles` kind with a prepare function that checks each `marketplace` against the tenant's `SkillMarketplace` resources. The declared-resources server in `backend/internal/platform/declarative/server.go` serves the bundle applier on `/internal/declared/skillbundles` in skills-service.

The API adds `GET /v1/bundles`, `GET /v1/bundles/{slug}`, `POST /v1/bundles`, `PATCH /v1/bundles/{slug}` and `DELETE /v1/bundles/{slug}`. For membership edits, PATCH applies `add_skills` and `remove_skills` to the locked row. A client that supplies `skills` replaces the complete list and cannot supply either edit field. A write checks that each Marketplace exists for the tenant. A skill the Marketplace does not serve is accepted and left out of every read of the bundle. Each write publishes `skills.bundle.created.v1`, `skills.bundle.updated.v1` or `skills.bundle.deleted.v1` with `events.Publish` inside its transaction.

**Consequences:** skills-service needs a database URL, a migrations entry in `cmd/migrate` and a role in the chart. The edge VirtualService routes `/v1/bundles*` to skills-service.

### Decision 2: Bundle Permissions

**Context:** Reading bundles uses `skills:read`. Creating and changing bundles needs a scope that existing roles can hold.

*   **Option A (chosen):** A new `skills:bundles:write` scope, held by `kora-builder` and the roles that include it.
*   **Option B (rejected):** Reuse `agents:types:delegated:write`. A skills-service route would depend on an agents scope, and a bundle reaches agents the writer cannot edit.

**Decision:** skills-service declares `skills:bundles:write` in `skills.Scopes()`, registers it with `initScopeRegistration` and requires it on every bundle write route. `kora-builder` in `backend/internal/policyservice/bundle/builtin_roles.go` gains it, and `kora-operator` inherits it. `platform-admin` holds it through `AdminScopes`.

**Consequences:** A builder can change a bundle that agents owned by other people use. The bundle page lists those agents.

**Context:** A run reads the files of a bundle's skills. Policy has to decide which agents may use which bundles.

*   **Option A (chosen):** Each bundle has a use scope, `skills:bundle:<slug>:use`. The vocabulary holds only `skills:bundle:use`, and grants accept the per-bundle form by shape. Grants accept `trigger:<id>:fire` the same way (`isTriggerFireScope` in `backend/internal/policyservice/api/service.go`).
*   **Option B (rejected):** skills-service registers a vocabulary entry for each bundle of each tenant, as the tool-gateway registers each MCP tool scope. The vocabulary is global, and every tenant would see the bundle slugs of every other tenant.

**Decision:** skills-service declares `skills:bundle:use` in `skills.Scopes()`. It covers every `skills:bundle:<slug>:use` by the prefix rule. `validateScopes` accepts `skills:bundle:<slug>:use` in a grant when the slug is a bundle slug. Roles also require the registered `skills:bundle:use` vocabulary entry. No built-in role holds a bundle scope, the same as MCP tool scopes. `platform-admin` holds `skills:bundle:use` through `AdminScopes`, and tenants grant bundle scopes to people through their own roles.

**Consequences:** A person can give an agent only the bundles whose scopes they hold. A tenant adds a role with `skills:bundle:use`, or with the scopes of single bundles, before its builders assign bundles.

### Decision 3: Agent Assignment

**Context:** An agent takes several bundles. Bundles live in skills-service and agents in kora-agents. Neither database can hold a foreign key to the other.

*   **Option A (chosen):** An `agent_bundles` join table in kora-agents that holds bundle slugs.
*   **Option B (rejected):** A `bundles TEXT[]` column on `agent_types`. The bundle page needs agents by bundle, and the join table indexes that lookup.

**Decision:**

```sql
CREATE TABLE agent_bundles (
    agent_type_id TEXT NOT NULL REFERENCES agent_types (id) ON DELETE CASCADE,
    bundle_slug   TEXT NOT NULL,
    PRIMARY KEY (agent_type_id, bundle_slug)
);
CREATE INDEX idx_agent_bundles_slug ON agent_bundles (bundle_slug);
```

`CreateAgentTypeRequest` gains `Bundles []string`, and `UpdateAgentTypeRequest` gains `Bundles *[]string` where nil leaves the assignment unchanged and an empty list clears it. `AgentType` returns `bundles`, `AgentSpec` gains `bundles`, and `agentCreateRequest` and `agentUpdateRequest` carry it. An API write checks each added slug through `GET /internal/v1/bundles?tenant={id}` on skills-service, behind the same system-caller check as the run resolution API (Decision 5), and a declared write does not check slugs. `newAgentFields` adds `bundles`, and `agents.agent.updated.v1` carries the change. `GET /api/v1/agent-types?bundle={slug}` lists the agents of a bundle. `AgentType.BundleScopes` compiles each assigned slug to `skills:bundle:<slug>:use`, and `EffectiveGrantScopes` adds them beside `MCPToolScopes`. A change to an agent's bundles reconciles its grant. The scope ceiling applies to the bundle scopes as to every other scope of the grant.

Deleting a bundle leaves its slug on agents. Agent reads and run resolution skip a slug that has no bundle.

**Consequences:** Assignment needs the agent's write scope and the scope of each bundle assigned. A new bundle created with a deleted bundle's slug reaches the agents that still hold the slug, and their grants still hold its scope.

### Decision 4: Skill Content Cache

**Context:** The read-through cache crawled a Marketplace on a person's request: one tree read and one `SKILL.md` read per skill, about 500 GitHub calls for a 500-skill repository. Every supporting file was a further call on first use. A Redis loss, or a commit older than the 12-hour TTL, made the next person wait on that crawl. Keys stay per tenant, and skill content has no durable store.

*   **Option A (rejected):** Keep the read-through crawl with per-skill keys. Each refill costs one call per file, and the first request after a loss waits on it.
*   **Option B (chosen):** Mirror each tenant Marketplace commit. A new commit is read from one tarball, or from a tree diff and the changed blobs. The result is written as per-tenant keys, and a background loop keeps the head current.
*   **Option C (rejected):** Keep a partial git clone per tenant and Marketplace on a skills-service volume. It needs a git binary and a volume on every replica, and the repositories are small enough that a tarball costs about the same per change.

**Decision:** Every key holds one tenant's content. The layout is:

*   `skills:{tenant}:{slug}:head` holds the served commit, the ETag of the last check, the check, ingest and refresh times, and the limits the commit was read with. It has no TTL.
*   `skills:{tenant}:{slug}:summaries:{commit}` holds the `SkillSummary` of each skill in path order.
*   `skills:{tenant}:{slug}:bodies:{commit}` holds the lowercased `SKILL.md` body of each skill in the same order.
*   `skills:{tenant}:{slug}:skill:{commit}:{path}` holds the zstd-compressed manifest of one skill: `SKILL.md`, and each supporting file with its path, size, mode and Git blob SHA.
*   `skills:{tenant}:blob:{blob sha}` holds one zstd-compressed file. A file that two of the tenant's Marketplaces or commits hold is stored once for that tenant.
*   `skills:{tenant}:ingest` holds the owner of the tenant’s ingest lease.
*   `skills:{tenant}:{slug}:failure` keeps its current meaning.

Content keys (`summaries`, `bodies`, `skill`, `blob`) carry a TTL of 30 days. An ingest stores its blobs for one hour and gives them the 30 days when it stores the commit. An ingest that keeps failing holds at most an hour of files outside the tenant budget. A check that keeps the served commit resets it for that commit's keys and blobs once a day. When a new commit is stored, the keys of the commit it replaced and the blobs only that commit held get a TTL of one hour. `head` has no TTL.

**Tenant budget:** `skillsService.limits.bytesPerTenant` (512 MiB) caps the skill files the served commits of one tenant's Marketplaces hold together. `head` records the bytes of its commit's distinct files. An ingest sums the other Marketplaces' heads and refuses, before it reads any file, a commit that would pass the cap. The commit served before stays served, and a Marketplace with none answers `507` with `marketplace_too_large`. The budget counts served commits. A blob that Redis evicts or expires is not charged. Replaced commits add at most one hour of their own files on top. The largest synthetic Marketplace measured holds 109 MB.

**Ingest:**

*   **Tree:** skills-service reads `GET /repos/{owner}/{repo}/git/trees/{commit}?recursive=1` with the tenant Marketplace's installation token. It selects skill folders and applies `skillsPerMarketplace`, `filesPerSkill`, `bytesPerFile` and `skillMdBytesPerMarketplace` to the tree.
*   **Missing blobs:** one pipelined `EXISTS` per blob SHA finds the files the tenant does not hold. Up to 50 missing files are read with `GET /repos/{owner}/{repo}/git/blobs/{sha}`. More are read from one `GET /repos/{owner}/{repo}/tarball/{commit}` as a stream.
*   **Archive bounds:** the stream stops after 100,000 entries or `skillsService.limits.archiveBytes` (256 MiB) of the skill files the ingest wants. Entries outside the skill folders count toward neither. The whole decompressed stream stops at eight times `archiveBytes`.
*   **Fallback:** the files an abandoned archive did not yield are read one by one with `git/blobs`, up to `skillsService.limits.fallbackReads` (500). With more left, the ingest fails without reading them, and the commit served before stays served. The next check tries the commit again.
*   **Archive entries:** an entry is read only when it is a regular file whose path below the archive's top folder is a file of the selected tree, with the tree's size. Absolute paths, `..` segments, symbolic links, hard links, devices and entries outside the tree are skipped before their body is read.
*   **Verification:** every file read, by blob or from the archive, must hash to its tree blob SHA. The `export-ignore`, `eol` and `export-subst` attributes can leave a file out of the archive or change it there. Such a file is read by its SHA within `fallbackReads`. A blob read that does not match fails the ingest. A file that is not UTF-8 text is left out of the manifest and not stored.
*   **Write order:** blobs, then manifests, then summaries and bodies, then `head`. A reader that finds `head` finds the rest. A failed ingest stores the blobs it verified, and the next ingest reads only the rest.
*   **Coalescing:** `singleflight` shares a Marketplace check within a replica. Across replicas, one owner holds the tenant lease from checking the current head through publication. This keeps simultaneous ingests from spending the same tenant budget. Readers can still use a warm head. A cold reader waits for a head or the lease.
*   **Failure:** a failed ingest leaves `head` on the last good commit. GitHub errors keep the existing classification and failure key.

**Freshness:** each replica checks every tenant Marketplace every `marketplace.checkIntervalSecs` (600), with 20% jitter, through `GET /repos/{owner}/{repo}/commits/{ref}` with the stored ETag. A `304` does not count against the installation's rate limit, and a replica's first check of a Marketplace falls anywhere in the interval. A changed commit starts an ingest, and `checkIntervalSecs` replaces the 12-hour `cacheTTLSecs`. A request is served `head` without a check for 1.5 intervals and with a check behind it for one hour past the interval. After that hour a request waits for the check. A revoked credential is served for at most that long. A refused credential or a missing repository at a check deletes `head`, and nothing of that Marketplace is served until an ingest succeeds.

**Loss of Redis:** Redis is configured to keep its data. When it loses a Marketplace's `head`, the next request or check of that Marketplace ingests it again within the ingest slots below, and the request waits on that ingest.

**Reads:** each replica holds the summaries and bodies of recent commits in memory, up to 16 MiB. `ListSkills` and the search over title, name, description and body read only that copy. `GetSkill` reads one manifest, and `GetSkillFile` reads one blob. A manifest or blob that Redis evicted is read again from GitHub by commit or by SHA before the request is answered. A manifest never outlives the possibility to read its blobs.

**Ingest slots:** each replica runs up to four ingests. A tenant has one ingest across all replicas. A tenant's slow or large ingests hold only that tenant's slot. An ingest that holds a slot ends after two minutes. A replica has at most 50 `git/blobs` reads in flight, ingests and evicted-blob reads together.

**Memory:** the chart sets `MEMORY_LIMIT_BYTES` from the container's memory limit, and skills-service sets its Go memory limit to 85% of it unless `GOMEMLIMIT` is set. `skillsService.runResolutions` (2) bounds the run resolutions one replica holds in memory at once.

**Budgets:** `bytesPerTenant`, `archiveBytes` and `fallbackReads` replace `fileCacheBytesPerMarketplace` and `bundleCacheBytesPerMarketplace`.

**Consequences:** A refill costs one tarball per Marketplace commit per tenant. A tenant that registers a public repository holds its own copy, and N tenants registering it cost N downloads per commit. Redis holds every file of every served commit of every tenant, about the compressed size of the skill folders, and evicts unread content after 30 days. A change reaches runs within about 10 minutes.

### Decision 5: Run Resolution API

**Context:** kora-agents needs the manifest of every skill of an agent's bundles at run start. It calls skills-service as a system component.

*   **Option A (chosen):** One internal call per run that resolves bundles to deduplicated skills with their manifests.
*   **Option B (rejected):** kora-agents reads each bundle and then each skill through the public API. A run start would take one call per bundle and one per skill. The public API requires a tenant-scoped platform token.

**Decision:** `POST /internal/v1/runs/skills` on skills-service requires kora-agents as the caller through `mw.RequireSystemCaller`. The mesh AuthorizationPolicy admits only `/system/kora-agents` on that path. The request carries the tenant ID and the bundle slugs. The response lists each bundle with its skills, and each skill once with every bundle that holds it. Each skill carries its marketplace, path, name, commit and manifest, or a reason it is not delivered. The manifest is the list of files with path, size, mode and Git blob SHA, `SKILL.md` included. The response holds no file content.

The reasons are `marketplace_unavailable` when the Marketplace cannot be read, `skill_unavailable` when the manifest cannot be read, and `too_large` when the skill would take the run's skill content past `skills.runSkillBytes` (8 MiB). Sizes come from the manifests, in bundle order and then skill order. A missing bundle, a removed Marketplace and a skill the Marketplace no longer serves are left out. At most `skills.runResolutions` resolutions run at once on a replica, and the rest wait.

`POST /internal/v1/blobs` on skills-service returns the files of a run's skills. session-manager calls it once at each run start with the agent's identity:

*   **Token:** the request carries no credential of its own. The identity-proxy sidecar on the agent pod injects the agent's platform token on every outbound request (`backend/internal/agents/server.go:84-86`, `backend/internal/agents/k8s.go:1848-1849`).
*   **Delegation:** session-manager calls the route under `/run/{run_id}`, and the identity-proxy attaches the run's delegation token on that path (`backend/internal/identityproxy/delegation.go`). skills-service mounts `mw.StripRunPrefix` at the server root, as the tool-gateway does.
*   **Middleware:** the route takes `mw.AuthMiddlewareWithRevocation` and `mw.DelegationMiddlewareWithBlocklist`, the chain of the tool-gateway's MCP route (`backend/internal/toolgateway/mcp_controller.go:77-87`).
*   **Principal and tenant:** the handler accepts only a token whose principal type is `AGENT` and takes the tenant from the token's `tenant_id` claim. The request body carries no tenant field for the handler to read.
*   **Policy check:** for each bundle the request lists, the handler calls `policy.Evaluator.Check` with resource type `skills`, path `bundle/<slug>`, action `use` and the run ID. The tool-gateway makes the same call for an MCP tool scope (`backend/internal/toolgateway/mcp_controller.go:265-271`). A delegated run passes only when its delegator also holds the scope. On a refusal the handler fetches the tenant's policy bundle at once and checks again, because an agent update writes its grant in the background. The engine starts such fetches at least a second apart per tenant, and callers share a fetch that starts after their denial. A bundle still refused answers the request with `403`.
*   **Network:** tenant namespaces reach skills-service on 8098 through the tenant ingress rule list in `charts/kora/templates/platform/netpols.yaml:105-109`. The AuthorizationPolicy that admits only `/system/kora-agents` to `/internal/v1/*` (`charts/kora/templates/skills-service/authorizationpolicy.yaml`) excludes the blob path. `charts/kora/templates/skills-service/authorizationpolicy-run-prefix.yaml` refuses every path under `/run/` except `/run/{*}/internal/v1/blobs`.

The request lists the run's bundle slugs and, per skill, its marketplace, commit, folder path and the SHAs wanted. A skill can want no SHAs. skills-service returns a SHA only when a bundle of the request holds the skill in the caller's tenant and the tenant's manifest of that skill at that commit lists it. It reads the file from `skills:{tenant}:blob:{sha}`, or from GitHub by SHA with the tenant's credential when Redis evicted it. Any other skill or SHA is `404`, including a skill held only by a bundle the request does not list and a SHA another tenant holds. A request holds at most 1 MiB of body, 500 skills and 50 bundles, lists each skill at a commit once, and reads at most `skills.runSkillBytes` of files. It checks each Marketplace's head once and holds one of the `skills.runResolutions` slots while it reads.

A typed client in `backend/internal/platform/clients/skills/client.go` embeds `httpclient.Base` for both routes.

**Consequences:** A run start moves a few KB of manifests through kora-agents and no skill files. A Marketplace that is unavailable marks only its own skills as not delivered. The run starts with the rest. Policy decides at each run start which bundles the run reads. A revoked bundle scope refuses the next run start, and files already in a run folder stay there. The harness in an agent pod can call the blob route with the agent's identity and read only the files of bundles its grant holds. No route admits another tenant's content.

### Decision 6: Delivery to the Harness

**Context:** Bundle skills must load in every harness from the first turn and stay unchanged for the run. The sandbox needs the files at the paths the harness lists: Codex reads a skill's files through commands, and skill scripts run in the sandbox. session-manager writes harness config in each profile's `Prepare`.

*   **Option A (chosen):** session-manager writes the skills into one folder under ConfigDir. Each harness reads it as an extra skills root, and the sandbox mounts it read-only at the same path.
*   **Option B (rejected):** Write skills into ConfigDir only. Codex cannot load a skill it selects, and no skill script runs.
*   **Option C (rejected):** Write skills into the run's working folder. The agent and the sandbox can edit the working folder.
*   **Option D (chosen in part):** session-manager fetches the files of a run's skills from skills-service by blob SHA into a per-tenant store. kora-agents resolves the skills and passes the manifests. The route takes the tenant from the caller's platform token and checks the run's bundle scopes.
*   **Option E (rejected):** kora-agents passes every file to session-manager on each run start. A burst of hundreds of run starts moves the same files hundreds of times through kora-agents, and every run start depends on Redis holding every file.

**Decision:** `CreateSessionRequest` and its mirror in `sessionmanager/server.go` gain `Skills []SessionSkill`, each with the skill's name and manifest and no file content. session-manager keeps a content store at `<workspaces volume>/.skills-store/<blob sha>`. The store is outside every run folder and never mounted into a sandbox. Before a run starts, session-manager calls `POST /internal/v1/blobs` for every resolved skill, including cache hits. Each request names all assigned bundles and at most 500 skills. The client splits requests above 1 MiB. Only missing SHAs need content. It checks each file's Git blob SHA on arrival and writes it atomically and read-only. A stored file that no longer hashes to its SHA is fetched again. Concurrent run starts on one pod fetch each SHA once. A fetch that fails answers the session request with `503`, and kora-agents retries the start. A refused bundle answers it with `403` and the code `skill_bundle_forbidden`. session-manager then copies each skill's files from the store into the skill folder under `ConfigDir/skills`, with the manifest's mode. Every folder and file is created through an `os.Root` on the skills root. A symlink in the run folder cannot send a write outside it. Each run gets its own copy. A run that changes a skill file changes neither the store nor another run. A run's copy costs at most `skills.runSkillBytes` of writes. When session-manager answers `skill_bundle_forbidden`, kora-agents returns the run to the queue while the agent changed less than 30 seconds ago, since its grant may not have reached the policy bundle yet. Otherwise the run fails with a `start_failed` error.

The store is a cache. Deleting it costs refetches on the next runs. Files that no run copied for 7 days are removed.

Each skill folder is `ConfigDir/skills/.claude/skills/<name>/`, and `ConfigDir/skills/.agents/skills` is a relative symlink to `../.claude/skills`. A skill's `name` must be a single path element other than `.` and `..`. A file path must pass `filepath.IsLocal`. A skill that fails a check is not written, and the run records it as `invalid_name` or `invalid_path`. When two skills share a name, the first in bundle order is written and the other is recorded as `duplicate_name`. A file with git mode 100755 is written executable.

Harness hooks run in the agent pod, and a skill can declare them. Claude Code's managed settings set `allowManagedHooksOnly`, `disableAllHooks` and an empty `allowedHttpHookUrls`. The Codex profile turns off its `hooks` and `skill_mcp_dependency_install` features.

Each profile adds the root:

*   **Claude Code and Codex:** `acp_runner.go` sends `AdditionalDirectories: [ConfigDir/skills]` on `session/new`, `session/resume` and `session/load`. Claude Code reads `.claude/skills` under it and Codex reads `.agents/skills`.
*   **OpenCode:** the profile adds `ConfigDir/skills/.agents/skills` to `skills.paths` in its config.

The sandbox pod gains a volume mount of the workspaces volume at `ConfigDir/skills` with the subPath `.runconfig/<run>/skills` and `readOnly: true`.

**Consequences:** Bundle skills are listed natively by every harness from the first turn. The agent cannot change them: Landlock makes ConfigDir read-only in the agent pod, and the sandbox mount is read-only. A skill script runs in the sandbox like any command. Claude Code runs with `bare` off. In bare mode it loads no skills. The first run of a skill version on a pod fetches its files. Later runs on that pod copy them from the store.

### Decision 7: Repository Skills

**Context:** Repositories are cloned below the harness's working folder during the run (Context). Every command passes through `sandbox-exec`.

*   **Option A (chosen):** `sandbox-exec` announces new repository skills in the output of the command that brought them in.
*   **Option B (rejected):** Rely on each harness's own discovery. No harness loads skills from a repository cloned during the run.
*   **Option C (rejected):** Add each cloned repository to the session with `session/resume` and `additionalDirectories`. The model sees the new root on Claude Code only.
*   **Option D (rejected):** Clone repositories before the session starts. kora does not know a run's repositories before the agent clones them.

**Decision:** After each command, `sandbox-exec` lists `<sandbox>/*/.claude/skills/*/SKILL.md` and `<sandbox>/*/.agents/skills/*/SKILL.md`. For each skill it has not announced in this run, it reads `name` and `description` from the frontmatter and appends to the command's output:

```
Skills found in <repo>:
- <name>: <description> (file: <path to SKILL.md>)
```

It announces each `SKILL.md` path once per `sandbox-exec` process. When a command's output exceeds 16 KiB, the announcement goes at the start of the next command's output. Claude Code moves output over its size limit to a file and shows only the start. Repository skills stay in the repository, writable like any file in it.

**Consequences:** One mechanism serves every harness. Skills nested deeper than the repository root are not announced. A `sandbox-exec` restart announces the skills again. When a harness adds skills to a running session natively, its runs can stop relying on the announcement.

### Decision 8: Run Record

**Context:** The run page shows each bundle and skill with its commit. The digest identifies the run's configuration for grades.

*   **Option A (chosen):** A `runs.skills` JSONB column with the resolution result without file content, and the delivered skills in the digest.
*   **Option B (rejected):** A `run_skills` table. The record is written once with the run and read whole with it.

**Decision:** `startClaimed` calls the resolution API before `InitRunAgentConfig`. The first attempt stores only the digest. Once the pod confirms session creation, the scheduler stores the winning digest and `runs.skills` together without file contents. A retry after a lost reply recovers that pair from the existing session. `agentConfigDigest` sets `Skills` to the sorted `marketplace:path@commit` of each delivered skill. The run API returns `skills`. A resolution call that fails starts the run with no skills and records `"error": "skills_unavailable"` with the run's bundles. The record carries each skill's manifest digest beside its commit.

**Consequences:** Two runs of an agent before and after a Marketplace commit have different digests. Grades compare them as different configurations.

### Decision 9: skills-service Availability

**Context:** Runs with assigned bundles depend on skills-service during resolution and delivery.

*   **Option A (chosen):** Two replicas with a PodDisruptionBudget.

**Decision:** `skillsService.replicas` defaults to 2 with a PodDisruptionBudget of `minAvailable: 1`.

**Consequences:** The replicas coordinate ingests through the tenant lease. Each replica checks every Marketplace on its own schedule. A `304` costs no rate limit.

---

## Decision

Bundles are a skills-service table and a `SkillBundle` resource. Agents reference them by slug in kora-agents. At run start kora-agents resolves the agent's bundles through one internal call and records the skills and commits on the run. session-manager writes the skills into a folder that every harness reads as an extra skills root and the sandbox mounts read-only. `sandbox-exec` announces the skills of each repository the agent clones. skills-service mirrors each tenant Marketplace commit into per-tenant Redis keys from one tarball or a tree diff, and keeps the head current with a conditional check every 10 minutes. session-manager copies each run's skills from a per-tenant store that it fills by blob SHA.

### Rationale

Bundles live in skills-service beside the catalog they reference. One service owns the bundle API, its scope and the check that each Marketplace exists. Agents hold bundle slugs in a join table. The two databases cannot share a foreign key, and the bundle page reads agents by slug from that table. A run start resolves its skills in one internal call that returns manifests without files. A burst of run starts moves no file content through kora-agents. session-manager fills its store by blob SHA and fetches only the files it lacks. skills-service reads a new Marketplace commit from one tarball or a tree diff. A Redis loss costs one download per Marketplace commit per tenant.

### Implementation

1.  **Cluster check:** On a dev cluster, with each of Claude Code, Codex and OpenCode and the current profile settings, including Claude Code's `bare` setting:
    *   A skill in `ConfigDir/skills` is listed from the first turn and read through the sandbox.
    *   The sandbox mount is read-only.
    *   A skill announced by `sandbox-exec` after a clone is used.
    *   The announcement survives each harness's output truncation.
    *   The scan time per command on the workspaces volume is measured.
2.  **Mirror:** Replace the crawl with the tarball and tree-diff ingest, the per-tenant key layout, the check loop and the ingest lock.
3.  **Bundles:** Add the skills-service database, the `skill_bundles` table, the API, the `skills:bundles:write` scope, the `SkillBundle` CRD and its applier, and the bundle fill on a new commit.
4.  **Assignment:** Add `agent_bundles`, the API and `AgentSpec` fields, the bundle filter on the agent list, and `GET /internal/v1/bundles` on skills-service with the system-caller check.
5.  **Delivery:** Add the resolution API, the skills client, `runs.skills`, the digest change, `SessionSkill`, the profile writers, `AdditionalDirectories` and the sandbox mount.
6.  **Repository skills:** Add the announcement to `sandbox-exec`.
7.  **Dashboard:** Build the Bundles tab, the bundle page, the skill page Bundles card, the agent Skills step and section, and the run page Skills section from the approved designs.
8.  **Store:** Add the blob route, manifests in the resolution response and `CreateSessionRequest`, session-manager's store and copies, and the manifest digest on the run record.

## Validation

*   Claude Code, Codex and OpenCode each list a bundle skill from the first turn and run its script in the sandbox (Implementation step 1).
*   A run's `skills` record lists the skills session-manager wrote to `ConfigDir/skills`, and the digest changes when a Marketplace commit changes a delivered skill.
*   After a Redis flush, skills-service refills each tenant Marketplace by read-through with one tarball on its next request or check.
*   A failed resolution starts the run without skills and records `skills_unavailable`. A failed blob fetch retries the start. A denied bundle stops it.

---

## Consequences

### Positive

*   A Redis loss costs one tarball per tenant Marketplace, read on demand.
*   A run start moves manifests through kora-agents, and files only the first time a pod sees them.

### Negative

*   skills-service gains a database and a declared-resources applier.
*   A run with no assigned bundles skips resolution. A run with resolved skills checks its permissions again at delivery, including when all files are cached.
*   Each tenant that registers a repository stores its own copy of the content in Redis and on its volume.
*   Repository skills reach Codex and OpenCode as command output, outside their native skill lists.

### Neutral

*   Bundles do not pin commits. A run receives the commit its Marketplace serves at the start.

---

## Related Decisions

*   [Agent Skills](2026-08-17-agent-skills.md)
*   [Declarative Resources](2026-10-24-declarative-resources.md)
*   [Event Spine](2026-11-06-event-spine.md)
*   [ACP Agent Harness Protocol](2026-11-07-acp-agent-harness-protocol.md)
*   [Graders](2026-11-19-graders.md)
