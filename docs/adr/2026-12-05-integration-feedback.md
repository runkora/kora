# Integration Feedback

**Status:** Accepted (Amended 2026-12-07)  
**Date:** 2026-12-05  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integration Feedback PRD](../prd/integration-feedback.md). kora writes the state of the runs a delivery started back to the GitHub or Slack item the event came from.

---

## Context

A delivery from an integration's trigger source starts runs, and kora writes nothing back to the item that caused it. [Chat Command Triggers](2026-10-20-chat-command-triggers.md) lists a platform acknowledgement in the chat and a Slack credentials connection as non-goals. Agents reply through MCP tools when their prompt asks them to.

The code the decision rests on:

*   **Integration contract:** `Definition` in `backend/internal/platform/integrations/integrations.go` has the optional capabilities `Events`, `Credentials`, `Tools` and `Accounts`. Each provider registers one `Definition` from its package under `backend/internal/platform/integrations/`.
*   **Credentials:** `kora-triggers` holds no provider credential. The egress gateway holds the GitHub App key and serves `POST /internal/connections/{name}/token` (`backend/internal/egressgw/mint_controller.go`). The endpoint admits the tool gateway as its one system caller, and the AuthorizationPolicy `kora-egress-gateway-mint` (`charts/kora/templates/egress-gateway/authorizationpolicy.yaml`) denies `/api/v1/internal/*` to every other principal. The endpoint serves only a connection whose registry entry has an `integration`. `MintStandalone` in `backend/internal/credentials/adapters/githubapp/githubapp.go` asks GitHub for the connection's whole `permissions` ceiling.
*   **Slack:** The Slack definition (`backend/internal/platform/integrations/slack/slack.go`) has no `Credentials`. Its bot token reaches only the tool gateway through `DefaultCredential` and identity for email matching.
*   **Run events:** The run events in `backend/internal/platform/events/catalog.go` include `agents.run.created`, `started`, `resumed`, `idle`, `completed`, `failed`, `budget_exhausted`, `terminated`, `errored`, `guardrail_paused` and `summarized`. `agents.run.errored` records a turn that ended in an error while the run continued. `RunPayload` carries the run id, the agent slug, the state, the start time, the trigger and the delivery that started the run, and carries no summary, no cost and no outcome of a turn. kora-agents stores no outcome of a turn on the run.
*   **Spine consumer:** `kora-triggers` reads the event log through `EventConsumer` (`backend/internal/triggers/consumer.go`). One replica at a time holds the consumer's advisory lock, and the cursor sits in `trigger_event_cursor`.
*   **Deliveries:** `trigger_delivery_runs` records each trigger outcome of a delivery with its `run_id`. The `dispatched` row is written after `StartRun` returns (`backend/internal/triggers/service_ingest.go`). A delivery that a newer fire replaced gets a `superseded` row. A routed delivery that joins a run gets a `joined` row with that run ([Trigger Routing](2026-10-19-trigger-routing.md)).
*   **Senders:** For a delivery that matched a trigger, `kora-triggers` resolves the sender through identity's `POST /identity/internal/integration-links/resolve` (`addMatchedContext` in `backend/internal/triggers/service_ingest.go`) and stores `sender_user_id` and `sender_match` on the delivery ([Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md)).
*   **Idle runs:** A run that waits for a reply ends when its session's idle timer fires (`backend/internal/agents/sessionmanager/session.go`). The session then closes on purpose and `CompleteRun` moves the run from idle to completed. A trigger run takes the trigger's `idle_timeout_secs` or the chart's `agents.idleTimeout.triggerSecs` (300 seconds), and a person's message moves it to the agent's own or the manual timeout (`backend/internal/agents/idle_timeout.go`).
*   **Registry:** The operator writes `integrations.json` in the `kora-integrations` ConfigMap that `kora-agents` and identity mount. An entry carries `namespace`, `connection` and `endpoint_pins`.
*   **Network:** `default-deny-all` in `charts/kora/templates/platform/netpols.yaml` denies egress, and `allow-external-https` admits port 443 for a fixed list of workloads without `kora-triggers`. The chart registers `api.github.com` and `slack.com` in ServiceEntries for a `REGISTRY_ONLY` mesh (`charts/kora/templates/platform/serviceentries.yaml`).
*   **Typed clients:** `backend/internal/platform/clients/github` and `backend/internal/platform/clients/slack` call the provider APIs, and `backend/internal/platform/clients/egressgateway` calls the mint endpoint. `NewDeclaredEndpointClient` in `backend/internal/platform/clients/httpclient/declared.go` returns an address-checked client for a declared endpoint.

Provider facts:

*   **GitHub check runs:** Only a GitHub App can write check runs. A check run carries `status`, `conclusion`, `details_url`, `external_id`, `output` and up to three `actions`. The pull request opens a check run's details on GitHub's checks page, and the page shows the actions and the `details_url` link. GitHub keeps a completed check run completed: an update back to `in_progress` is accepted and changes nothing.
*   **GitHub commit statuses:** `POST /repos/{owner}/{repo}/statuses/{sha}` sets a status with `state` (`pending`, `success`, `failure` or `error`), `target_url`, `description` (at most 140 characters) and `context`. GitHub keeps the latest status per context on a commit, and a repeated write replaces it. The pull request links the status straight to `target_url`, and the write needs the `statuses: write` permission.
*   **GitHub reactions:** A reaction's `content` is one of `+1`, `-1`, `laugh`, `confused`, `heart`, `hooray`, `rocket` and `eyes`. GitHub has no check mark and no cross mark reaction. GitHub returns the existing reaction when the App adds a content it already added.
*   **Slack:** `reactions.add` and `reactions.remove` need `reactions:write`, and `chat.postEphemeral` needs `chat:write`. The bot token of a Slack integration already carries both scopes ([Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md), section 12).

### The Three Questions

*   **Who is this agent?** Agents gain no identity. A feedback write acts as the integration's GitHub App or Slack bot.
*   **What can it access?** Agents gain no access. `kora-triggers` gains short-lived integration tokens narrowed to the feedback permissions. The Slack connection serves the mint only and classifies no agent request.
*   **How does it connect?** `kora-triggers` becomes the second caller of the egress gateway's mint endpoint. It gains egress to the provider API and calls it with the minted token through the declared-endpoint client. No new pod holds a long-lived provider credential.

### Goals

*   A delivery that starts or joins runs shows their state on its origin until the runs end.
*   Each GitHub pull request event gives one commit status per agent it starts, linked to the run and usable as a required check.
*   Provider logic for feedback lives in the integration package.
*   A failed write never changes a run and records an event.

### Non-Goals

*   Feedback on a delivery that started or joined no run.
*   A per-trigger switch.
*   A status verdict set by the agent.
*   A status comment edited in place on a pull request.
*   Feedback for Plane, GitLab and Atlassian.
*   Buttons on GitHub that stop or re-run a run. A person stops a run on its run page.

---

---

## Decision Drivers

*   Every trigger on an integration gives the same feedback with no trigger setup.
*   A new integration adds feedback in its own package, and `kora-triggers` holds no provider field name.
*   No new pod mounts a long-lived provider credential, and the egress gateway gains no proxy path for a platform component.
*   A person reaches a run from the pull request in one click.
*   Feedback never delays, fails or holds a run.
*   Feedback adds no consumer, no cursor, no table and no change to the event stream or to kora-agents.

---

## Considered Options

### Decision 1: Where Feedback Lives

*   **Option A (chosen):** `Feedback` is a capability on `integrations.Definition`. The integration package reads the origin from an event and renders the state of the origin's runs to it. `kora-triggers` stores the origin on the delivery, follows the runs and calls the integration.
*   **Option B (rejected):** `kora-triggers` owns feedback for each provider. Each new integration would need provider code in `triggers`, and the contract would not list what an integration provides.
*   **Option C (rejected):** Agents acknowledge through their own MCP tools. The acknowledgement would depend on each agent's prompt, and a run that fails before its first turn would write nothing.

### Decision 2: Where the Write Credential Comes From

*   **Option A (chosen):** The egress gateway's mint endpoint admits `kora-triggers` as a second caller and returns a short-lived token per write. A Slack bot-token connection adapter lets the mint cover Slack.
*   **Option B (rejected):** The egress gateway gains a proxy path for system principals that injects the credential into `kora-triggers`' calls. A second egress path would need its own classification, policy and mesh route for a platform caller.
*   **Option C (rejected):** `kora-triggers` mounts the GitHub App key and the bot token. A second pod would hold long-lived provider credentials.

### Decision 3: How Feedback Is Switched

*   **Option A (chosen):** `spec.feedback.enabled` on the `Integration`, true by default.
*   **Option B (rejected):** A switch on each trigger. One origin can start runs from several triggers, and a mixed setting would leave a message with feedback from some of its runs.

### Decision 4: Which Deliveries Get Feedback

*   **Option A (chosen):** Only the deliveries with a `dispatched` or `joined` row hold a run.
*   **Option B (rejected):** Denied and unmatched deliveries also get feedback. A reaction on every message the bot sees would tell senders which triggers exist and which senders a restriction refuses.
*   **Option C (rejected):** A delivery that a coalescing window replaced also gets the feedback of the run it folded into. Each run event would follow the fold chain through recursive lookups, and a status on a replaced commit is not shown.

### Decision 5: How Writes Are Scheduled

*   **Option A (chosen):** Each change of a run's view marks the deliveries that hold the run due, and one writer renders each due delivery with idempotent writes. The writer runs under the existing event consumer's lock, and a failed write is tried again by a sweep one minute later.
*   **Option B (rejected):** A write queue with its own consumer, desired and reported states, and leased claims. It adds state and failure modes that re-rendering with idempotent writes does not need.

### Decision 6: Where the Run View Comes From

*   **Option A (chosen):** The run event payloads. Each run event writes the run's agent, state, start time and the outcome of its last turn on the deliveries that hold the run.
*   **Option B (rejected):** Each render reads the run from a new kora-agents endpoint. kora-agents keeps no outcome of a turn.

### Decision 7: How a New Push Supersedes Older Statuses

*   **Option A (chosen):** An origin carries a supersede group, and an origin of a new push marks the older origins of its group superseded. Each superseded origin marks its own pending statuses superseded.
*   **Option B (rejected):** Render supersedes the statuses on the commit in the push's `before` field. It misses the commits before that one when pushes coalesce, and the group mark already covers the `before` commit.
*   **Option C (rejected):** Render reads the other origins of the pull request and judges their statuses. It needs a lookup across origins and per-agent status keys in each origin's state.

### Decision 8: What a Pull Request Shows

*   **Option A (chosen):** One commit status per agent, linked to the run page. It stays `pending` until the run ends.
*   **Option B (rejected):** One check run per agent, with a Stop button and GitHub's Re-run. GitHub opens a check run's details on its checks page and shows the buttons only there. A person reaches the run in more clicks. GitHub also keeps a completed check run completed. A check run that completes while its run waits for a reply cannot follow the run when it resumes.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A, Decision 6 A, Decision 7 A, Decision 8 A.

### Architecture

```
  GitHub / Slack ──webhook──► kora-triggers ingest ──► delivery + feedback column
                                                            ▲ run view, due
  kora-agents ──run events──► kora-events ──stream──► event consumer
                                                            │ sweep under the consumer's lock
                                                            ▼
                                                    render due deliveries
                                         mint │                    │ write
                                              ▼                    ▼
                                       egress gateway       GitHub / Slack API
```

### 1. The Feedback Capability

`Definition` gains a `Feedback` field that GitHub and Slack implement. A nil `Feedback` means the integration writes nothing back. The contract lives in `backend/internal/platform/integrations/feedback.go`.

```go
// Feedback writes the state of a delivery's runs back to the item the event came from.
type Feedback interface {
	// Origin reads the item an event came from. ok is false for an event that gets no feedback.
	Origin(eventType string, doc any) (origin Origin, ok bool)
	// Render writes the state of runs to the origin and returns the state it keeps there.
	Render(ctx context.Context, w Writer, origin Origin, runs []RunView) (State, error)
	// Permissions are the permissions a token for writes to origin asks for, or nil.
	Permissions(origin Origin) map[string]string
}

// Origin is the item an event came from.
type Origin struct {
	Fields     map[string]string // the provider's ids the writes need
	State      State             // what Render kept on the origin
	Supersede  string            // groups the origins of one item, such as a pull request
	Replaces   bool              // an origin that supersedes the origins of its group with a lower Order
	Order      string            // the provider's time of the item, kept by a replay
	Superseded bool              // set on an origin a newer one of its group replaced
}

// RunView is one run of an origin, oldest first.
type RunView struct {
	RunID, Agent, URL string
	Phase             Phase   // queued, working, waiting, ended
	Outcome           Outcome // success, failure, action_required, cancelled
	Started           bool    // a run the delivery started, unset for one it joined
}
```

`Writer` carries the minted token, the API base URL, the integration's namespace and endpoint pins, and the product name. `Render` returns `ErrFeedbackUnavailable` for a failure that can pass and `ErrFeedbackRefused` for any other. `Render` builds the provider's existing address-checked client, `NewEndpointClient` in `backend/internal/platform/clients/github` or `NewClient` in `backend/internal/platform/clients/slack`, from the namespace and pins. The contract package holds no provider code, and `backend/internal/triggers` holds no provider field name.

### 2. Origin on the Delivery

`fanOut` calls `Feedback.Origin` after `identifySender` for a delivery of a source with an `integration` whose registry entry has `feedback` true. It stores the origin on the delivery, due at once, after admission queues the delivery's first fire. A delivery that queues no fire stores no origin.

```sql
ALTER TABLE trigger_deliveries ADD COLUMN feedback JSONB;
ALTER TABLE trigger_deliveries ADD COLUMN feedback_due_at TIMESTAMPTZ;

CREATE INDEX idx_trigger_deliveries_feedback_due ON trigger_deliveries (feedback_due_at) WHERE feedback_due_at IS NOT NULL;
CREATE INDEX idx_trigger_deliveries_feedback_supersede ON trigger_deliveries (tenant_id, (feedback->>'supersede')) WHERE feedback ? 'supersede';
CREATE INDEX idx_trigger_delivery_runs_run ON trigger_delivery_runs (run_id) WHERE run_id IS NOT NULL;
```

*   `feedback` holds the integration, the origin's fields, state and supersede group, and a view of each run by run id.
*   `feedback_due_at` is when the writer renders the delivery next.
*   Delivery retention deletes the feedback with its delivery.
*   A redelivery stores its own origin.
*   An origin that replaces its group marks the group's origins of the same integration with a lower `Order` superseded and due. An origin stored after a replacing origin of a higher `Order` is stored superseded. A replay of an old push keeps its old `Order` and supersedes nothing newer.

### 3. Following Runs

The existing `EventConsumer` follows the runs. Its handler updates the run's view before it matches event triggers, and the cursor advances after both.

A run's view is held by the delivery in the event's `RunPayload.DeliveryID` and by the deliveries with a `dispatched` or `joined` row for the run. Each run event writes the view from its payload: the agent, the state and the start time. The view also keeps the outcome of the run's last turn:

*   **`started` and `resumed`:** The outcome is cleared.
*   **`errored`:** The outcome becomes failure.
*   **`guardrail_paused`:** The outcome becomes action_required.

`created`, `idle`, `completed`, `failed`, `budget_exhausted` and `terminated` keep the outcome. A delivery becomes due only when the run's view on it changed.

When `kora-triggers` writes the `dispatched` or `joined` row, a delivery with no view of the run yet takes the view of the delivery that started the run, or a queued view of the trigger's agent. The run's events can reach the consumer before that row exists, and a joined run may record no event after it. The view on the delivery in `RunPayload.DeliveryID` is marked as started. A GitHub commit status follows a started view, and a joined view on a push origin (section 5).

### 4. Rendering, Writes and Retries

The replica that holds the event consumer's advisory lock runs the sweep beside the stream. Every two seconds it reads up to 20 due deliveries and renders them one at a time. It stops when the lock is lost, and the lock is released after the sweep returns.

For each delivery the sweep:

1.  Builds the `RunView` of each run with a known agent, oldest first by start time. The run page URL comes from the console URL that the chart renders into `kora-triggers`' config.
2.  Mints a token for the integration's connection with the permissions `Feedback.Permissions` returns for the origin.
3.  Calls `Render` and stores the returned `State`.

The view's state sets the phase and outcome:

*   **`pending` and `starting`:** The phase is queued.
*   **`active` and `completing`:** The phase is working and the outcome is success.
*   **`idle`:** The phase is waiting and the outcome is the last turn's outcome, or success.
*   **`completed`:** The phase is ended and the outcome is the last turn's outcome, or success.
*   **`failed`:** The phase is ended and the outcome is failure.
*   **`budget_exhausted`:** The phase is ended and the outcome is action_required.
*   **`terminated`:** The phase is ended and the outcome is cancelled.

An idle run ends when its idle timeout expires and records `agents.run.completed`. A person can also terminate it.

A reaction shows one state for all the runs of an origin. `integrations.Reaction` returns the first matching rule:

1.  **Working:** Any run is queued or working.
2.  **Failed:** Any run has outcome failure or action_required, whether it ended or waits for a reply.
3.  **Waiting:** Any run is waiting.
4.  **Succeeded:** Every run ended with outcome success or cancelled.

Each provider shows the state with one reaction:

*   **GitHub:** `eyes` for working and waiting, `rocket` for succeeded, and `confused` for failed.
*   **Slack:** `eyes` for working, `hourglass_flowing_sand` for waiting, `white_check_mark` for succeeded and `x` for failed.

Every provider write except the Slack link post is idempotent. A write either finds what kora wrote before and updates it, or repeats a write whose second effect is none. `State` records each Slack link sent, and a render posts no link twice unless a post's answer was lost. `State` also records what each item last showed, and a render makes no call for an item that has not changed. A render that fails part way returns the `State` it kept, and the next render continues from it.

Failures follow these rules:

*   A provider outage, a rate limit, a network failure, a timeout and a mint that fails with a 5xx set `feedback_due_at` one minute later. The sweep renders the delivery again from the current views.
*   Any other provider failure, and a mint refused with a 4xx, clear `feedback_due_at`. The next change of one of the delivery's runs makes it due again.
*   A render cut off by a lost lock or a stopping replica keeps the delivery due and records no event.
*   A run change during a render keeps the delivery due. The write record changes `feedback_due_at` only while it holds the value the sweep read.
*   A delivery stops retrying when retention deletes it.
*   The sweep reads the registry entry's `feedback` before each render, and a delivery of an integration with feedback off settles with no write.
*   No run state, run transition or dispatch waits on a write or reads its result.
*   Each write logs the integration and the delivery, and never the token.

A failed render records `triggers.feedback.write.v1` on the spine once per failure streak and reason. The delivery's feedback keeps the reason of the current streak, and a successful render clears it. The event carries the integration, the provider, the delivery and a reason from `unavailable`, `refused` and `mint_failed`. A successful render records no event.

### 5. GitHub

`Feedback.Origin` reads these events:

*   **`pull_request` and `pull_request_review`:** A status origin on `pull_request.head.sha`. The supersede group is the repository id and the pull request number. A `pull_request` event with action `synchronize` replaces the group. `Order` is `pull_request.updated_at`.
*   **`issues`:** A reaction origin on the issue.
*   **`issue_comment`:** A reaction origin on the comment.
*   **`pull_request_review_comment`:** A reaction origin on the review comment.

Every other event has no origin.

**Commit statuses:** A status origin writes one commit status per agent for the runs its delivery started. A run it joined has no status from it, except on an origin that replaces its group: a push carries a new commit, and the joined run gets its status there. Runs of one agent from one origin share that status.

*   The context is `<product> / <agent>` with the product name from `internal/platform/brand` (e.g., `kora / code-reviewer`).
*   `target_url` is the run page of the working run, else of the waiting run, else of the latest run.
*   `State` keeps the state, description and link last sent per agent. Render skips an agent whose status would not change, and otherwise posts the status again. A repeated post replaces the status of its context. Render keeps no status id and makes no lookup.
*   The status stays `pending` while any of the agent's runs is queued, works or waits for a reply, with the description "Queued", "Working" or "Waiting in `<product>`". It completes only when every run ended.
*   An ended run sets `success` for outcome success, `failure` for outcome failure, and `error` for outcome action_required ("Needs attention") and cancelled ("Stopped"). A run that ends after a failed turn keeps outcome failure.

**Supersede:** A superseded origin sets each of its statuses last sent as `pending` to `success` with the description "Superseded by a newer commit." It does this once, records it in `State` and then writes nothing.

**Reactions:** When the reaction's state changes, Render removes the reaction it added by the id in `State` and adds the new one. A removal that GitHub answers with 404 counts as success. `State` marks a reaction pending until its create answers. After a create whose answer was lost, the next render lists the item's reactions and removes the others by the App's bot. The reaction it creates names that bot.

**Permissions:** `Feedback.Permissions` returns `statuses: write` for a status origin, and `issues: write` with `pull_requests: write` for every reaction origin: an issue, an issue comment or a review comment. A comment on a pull request belongs to the pull request, so GitHub needs `pull_requests: write` to react to it, and the webhook event does not say whether an issue comment is on a pull request. A failed write's `triggers.feedback.write.v1` event carries the provider's HTTP status. An App without `statuses: write` still writes reactions. The egress gateway lets `kora-triggers` mint only subsets of these three. The GitHub App needs these permissions, and no check runs permission or `check_run` event subscription. An `Integration` that declares a `spec.github.permissions` ceiling must include them.

### 6. Slack

`Feedback.Origin` reads `mention` and `direct_message` deliveries into a reaction origin on the message's channel and `ts`, with the sender and the thread in its fields. A reply in a thread is an origin of its own.

*   Render swaps the emoji with `reactions.remove` and `reactions.add`. Slack's `no_reaction` on the removal and `already_reacted` on the addition count as success. After an addition whose answer was lost, the next render also removes the bot's other feedback emoji. Slack removes only the caller's own reaction.
*   Render posts the sender one `chat.postEphemeral` in the thread for each run the delivery started once it is past queued: "Follow the `<agent>` run in `<product>`." with the run link. `State` records each run it posted. A reply that joins a run posts no link. A render that fails after a post can post that link again on the retry. kora accepts this rare duplicate: recording the post before the call could lose the link for good, and a lost link is worse than a repeated one.

### 7. Credentials

**Mint caller:** The mint endpoint admits two system callers, `tool-gateway` and `kora-triggers`. `kora-egress-gateway-mint` admits `<trustDomain>/system/kora-triggers` beside the tool gateway. Two NetworkPolicies open the admin port between `kora-triggers` and the egress gateway: `allow-triggers-egress-gateway-mint` on the egress gateway and `allow-triggers-mint-egress` on `kora-triggers`. `kora-triggers` calls the endpoint through the typed client in `backend/internal/platform/clients/egressgateway` with its own system token.

**Provider egress:** `kora-triggers` joins the workloads that `allow-external-https` admits on port 443. The existing ServiceEntries for `api.github.com` and `slack.com` cover its calls on a `REGISTRY_ONLY` mesh. With `integrations.allowInNamespaceProviderEndpoints` on, the chart adds a NetworkPolicy for `kora-triggers` egress to tenant namespaces and a `Sidecar` entry for tenant Services, beside the ones identity and the egress gateway have.

**Narrowed mint:** The request body gains an optional `permissions` map. The GitHub App adapter asks GitHub for those permissions and refuses with 409 a permission above the connection's ceiling. A connection with no ceiling sends the list and GitHub refuses a permission the installation lacks. The cache key holds the permission list.

**Per-caller binding:** The mint endpoint binds each caller to the adapters and permissions it may mint. Any other request gets 403.

*   The tool gateway mints a `github_app` connection at its whole ceiling, with no `permissions` map. It cannot mint a `slack_bot` connection.
*   `kora-triggers` mints a `slack_bot` connection. It mints a `github_app` connection only with a non-empty `permissions` map whose keys are drawn from `statuses`, `issues` and `pull_requests` and whose values are all `write`.

**Slack connection adapter:** A new adapter type `slack_bot` serves a Slack integration's connection.

*   The Slack definition gains `Credentials`. It projects a `Connection` with adapter `slack_bot`, the Secret key in `slack.botTokenRef` and no base host. It projects no connection when the integration sets no bot token.
*   The connection has no base host. The host conflict rule refuses two connections on one host unless both are `github_app`, and an agent call to `slack.com` would select a connection that refuses every request.
*   `MintStandalone` returns the bot token from the Secret. The response carries no expiry.
*   `Classify` refuses every agent request. An agent reaches Slack only through the Slack MCP server.
*   The ValidatingAdmissionPolicy `kora-integration-children` refuses a `slack_bot` `Connection` without an `Integration` owner. It applies the rule it applies to a `github_app` connection.
*   The tool gateway keeps sending the bot token through the static header path.

**API endpoint:** `kora-triggers` mounts the `kora-integrations` ConfigMap. Each registry entry gains `feedback` and `api_url`. `api_url` is the integration's API base URL after its declared override. `Writer` carries the entry's namespace and `endpoint_pins`. `kora-triggers`, `kora-agents` and identity read `integrations.json` through one reader, `integrations.Registry` in `backend/internal/platform/integrations/registry.go`, each into its own entry type. It re-reads the file when its modification time or size changes, and keeps the last good contents while the file does not parse.

### 8. The Feedback Setting

`Integration.spec` gains `feedback.enabled`, a boolean with the default true.

```yaml
spec:
  provider: github
  feedback:
    enabled: false
```

The operator writes the value to the registry entry as `feedback`. A provider whose definition has no `Feedback` ignores the setting. Turning feedback off stops new origins and every render that has not run.

### Rationale

None at this time.

---

## Validation

Unit tests cover:

*   The origin of each GitHub and Slack event, its supersede group, and no origin for other events.
*   The phase and outcome of each run state when the last turn failed and when it did not, and the order of runs by start time.
*   The reaction for each mix of run states on GitHub and Slack, including a waiting run whose turn errored.
*   One Slack link per run the delivery started, and none for a joined run.
*   The commit status state, description and link for each phase and outcome, including a waiting run after a failed turn.
*   A status written per agent and written again only when it changed, none for a joined review, and one on the new commit for a joined push.
*   A superseded origin marking its pending statuses superseded once, and writing nothing after.
*   A retry one minute later for an outage, a timeout and an unavailable mint, no retry for a refusal or a refused mint, and the failed write event.
*   The view each run event writes.
*   The mint refusal of a caller other than the tool gateway and `kora-triggers`, and of a permission above the ceiling.

`TestPostgres_*` tests cover the view a run event writes on the starting and joined deliveries and due only on a change, the seed of a joined delivery, the supersede of a group's older deliveries, and the write record that keeps a delivery due after a run change during its render.

The local cluster checks use a stand-in provider reached through `spec.endpoints.api`:

*   A pull request delivery sets one status per agent that stays `pending` while the run waits and completes when the run ends. A joined review delivery sets no second status, and a new push marks the older commit's statuses superseded.
*   A comment delivery gets `eyes`, keeps it while the run waits, and then `rocket`.
*   A Slack mention gets `eyes`, `hourglass_flowing_sand` and `white_check_mark`, and one ephemeral message.
*   A stand-in that answers 500 leaves the run unchanged and records `triggers.feedback.write.v1`.
*   `spec.feedback.enabled: false` writes nothing.

---

## Consequences

### Positive

*   The chat trigger acknowledgement needs no prompt and no MCP grant.
*   A required status holds the merge until the agent's run ends.
*   The event consumer and the sweep in `kora-triggers` serve every integration that implements `Feedback`.

### Negative

*   A GitHub item shows `rocket` for success and `confused` for failure.
*   A required status blocks the merge while its run waits for a reply, until the idle timeout ends the run or a person stops it.
*   The pull request has no Stop or Re-run button.
*   A person opens the run page for a run summary and cost. The status carries neither.
*   A comment folded into a newer delivery by a coalescing window shows no reaction.
*   A new push supersedes the older commits' statuses of every agent, including agents the push does not start.
*   The egress gateway's mint endpoint returns credentials to a second service. Its safety rests on the caller list, the per-caller binding and the mesh policy.
*   The mint request body names the tenant. An admitted caller can mint for any tenant's integration connection within its binding. The tool gateway shares this limit.
*   `kora-triggers` holds provider tokens in memory for the length of a write.
*   A Slack integration projects a `Connection` that appears in the connection catalog with no actions.
*   Each render costs provider API calls against the App's or bot's rate limit.
*   Each run event updates the `trigger_deliveries` rows that hold the run.
*   One replica renders every delivery. A slow provider delays the renders of other deliveries in the same sweep.
*   A write that keeps failing for now is tried every minute until its delivery ages out.
*   The event log shows failed writes only.
*   Two deliveries about one issue or comment share its reaction. A swap by one removes the other's reaction.
*   An unreadable registry file counts as feedback off until it is readable again.
*   A superseded run keeps running after its status is marked superseded.
*   A superseded status shows `success`. GitHub has no skipped state for a status.
*   An admin adds `statuses: write` to the GitHub App. Until then, status writes fail and record events.
*   Feedback is on for every existing integration once the feature ships.

### Neutral

*   Agents keep replying through their MCP tools.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the `Definition` contract this extends, the mint endpoint and the registry file. The Slack connection adapter non-goal is superseded in part.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): the sender resolution a delivery records.
*   [Chat Command Triggers](2026-10-20-chat-command-triggers.md): superseded in part.
*   [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md): a replaced delivery gets no feedback.
*   [Trigger Routing](2026-10-19-trigger-routing.md): the `joined` rows a run's view follows.
*   [Event Spine](2026-11-06-event-spine.md): the run events the event consumer reads.

---

## References

*   [GitHub REST API: commit statuses](https://docs.github.com/en/rest/commits/statuses)
*   [GitHub REST API: check runs](https://docs.github.com/en/rest/checks/runs)
*   [GitHub REST API: reactions](https://docs.github.com/en/rest/reactions/reactions)
*   [Slack reactions.add](https://docs.slack.dev/reference/methods/reactions.add)
*   [Slack chat.postEphemeral](https://docs.slack.dev/reference/methods/chat.postEphemeral)
