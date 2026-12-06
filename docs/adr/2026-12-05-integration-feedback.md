# Integration Feedback

**Status:** Accepted  
**Date:** 2026-12-05  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integration Feedback PRD](../prd/integration-feedback.md). kora writes the state of the runs a delivery started back to the GitHub or Slack item the event came from, and a person stops or re-runs an agent from its GitHub check.

---

## Context

A delivery from an integration's trigger source starts runs, and kora writes nothing back to the item that caused it. [Chat Command Triggers](2026-10-20-chat-command-triggers.md) lists a platform acknowledgement in the chat and a Slack credentials connection as non-goals. Agents reply through MCP tools when their prompt asks them to.

The code the decision rests on:

*   **Integration contract:** `Definition` in `backend/internal/platform/integrations/integrations.go` has the optional capabilities `Events`, `Credentials`, `Tools` and `Accounts`. Each provider registers one `Definition` from its package under `backend/internal/platform/integrations/`.
*   **Credentials:** `kora-triggers` holds no provider credential. The egress gateway holds the GitHub App key and serves `POST /internal/connections/{name}/token` (`backend/internal/egressgw/mint_controller.go`). The endpoint admits the tool gateway as its one system caller, and the AuthorizationPolicy `kora-egress-gateway-mint` (`charts/kora/templates/egress-gateway/authorizationpolicy.yaml`) denies `/api/v1/internal/*` to every other principal. The endpoint serves only a connection whose registry entry has an `integration`. `MintStandalone` in `backend/internal/credentials/adapters/githubapp/githubapp.go` asks GitHub for the connection's whole `permissions` ceiling.
*   **Slack:** The Slack definition (`backend/internal/platform/integrations/slack/slack.go`) has no `Credentials`. Its bot token reaches only the tool gateway through `DefaultCredential` and identity for email matching.
*   **Run events:** The run events in `backend/internal/platform/events/catalog.go` include `agents.run.created`, `started`, `resumed`, `idle`, `completed`, `failed`, `budget_exhausted`, `terminated`, `errored`, `guardrail_paused` and `summarized`. `stateEventType` in `backend/internal/agents/spine_events.go` maps idle to active to `agents.run.resumed`. `agents.run.errored` records a turn that ended in an error while the run continued. `agents.run.message_received` records a message to a run. `RunPayload` carries the run id, the agent slug, the state, the trigger and the delivery that started the run, and carries no summary or cost.
*   **Spine consumer:** `kora-triggers` reads the event log through `EventConsumer` (`backend/internal/triggers/consumer.go`). One replica holds an advisory lock and the cursor sits in `trigger_event_cursor`.
*   **Deliveries:** `trigger_delivery_runs` records each trigger outcome of a delivery with its `run_id`. The `dispatched` row is written after `StartRun` returns (`backend/internal/triggers/service_ingest.go`). A delivery replaced by a newer fire gets a `superseded` row whose `superseded_by` names the replacing delivery. The `replace` overflow mode writes the same row for an unrelated waiting fire (`backend/internal/triggers/admission.go`). A coalescing trigger records each delivery's key in `trigger_delivery_keys`, and a third fire in one window replaces the second ([Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md)). A routed delivery that joins a run gets a `joined` row with that run ([Trigger Routing](2026-10-19-trigger-routing.md)).
*   **Senders:** For a delivery that matched a trigger, `kora-triggers` resolves the sender through identity's `POST /identity/internal/integration-links/resolve` (`addMatchedContext` in `backend/internal/triggers/service_ingest.go`) and stores `sender_user_id` and `sender_match` on the delivery ([Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md)). `user_profiles` stores each person's `roles` from their last sign-in.
*   **Run scopes:** `agents:runs:<slug>:write` covers starting, messaging and terminating runs of one agent (`backend/cmd/kora-agents/main.go`). `kora-triggers` holds a policy evaluator (`policy.NewEvaluator` in `backend/cmd/kora-triggers/main.go`).
*   **Idle runs:** A run that waits for a reply ends when its session's idle timer fires (`backend/internal/agents/sessionmanager/session.go`). The session then closes on purpose and `CompleteRun` moves the run from idle to completed. A trigger run takes the trigger's `idle_timeout_secs` or the chart's `agents.idleTimeout.triggerSecs` (300 seconds), and a person's message moves it to the agent's own or the manual timeout (`backend/internal/agents/idle_timeout.go`).
*   **Registry:** The operator writes `integrations.json` in the `kora-integrations` ConfigMap that `kora-agents` and identity mount. An entry carries `namespace`, `connection` and `endpoint_pins`.
*   **Network:** `default-deny-all` in `charts/kora/templates/platform/netpols.yaml` denies egress, and `allow-external-https` admits port 443 for a fixed list of workloads without `kora-triggers`. The chart registers `api.github.com` and `slack.com` in ServiceEntries for a `REGISTRY_ONLY` mesh (`charts/kora/templates/platform/serviceentries.yaml`).
*   **Typed clients:** `backend/internal/platform/clients/github` and `backend/internal/platform/clients/slack` call the provider APIs, and `backend/internal/platform/clients/egressgateway` calls the mint endpoint. `NewDeclaredEndpointClient` in `backend/internal/platform/clients/httpclient/declared.go` returns an address-checked client for a declared endpoint.

Provider facts:

*   **GitHub checks:** Only a GitHub App can write check runs. A check run carries `status`, `conclusion`, `details_url`, `external_id`, `output` and up to three `actions`. An action's `label` and `identifier` are at most 20 characters and its `description` at most 40. GitHub sends `check_run` with `requested_action` when a person presses an action and `rerequested` when a person re-runs the check. The GitHub documentation does not state whether a completed check run can move back to `in_progress`.
*   **GitHub reactions:** A reaction's `content` is one of `+1`, `-1`, `laugh`, `confused`, `heart`, `hooray`, `rocket` and `eyes`. GitHub has no check mark and no cross mark reaction.
*   **Slack:** `reactions.add` and `reactions.remove` need `reactions:write`, and `chat.postEphemeral` needs `chat:write`. The bot token of a Slack integration already carries both scopes ([Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md), section 12).

### The Three Questions

*   **Who is this agent?** Agents gain no identity. A feedback write acts as the integration's GitHub App or Slack bot. A Stop or Re-run press acts as the presser's linked kora account. kora authorizes it against that account's grants and records the account as the actor of the press event. The call to `kora-agents` carries the token of the trigger that started the run.
*   **What can it access?** Agents gain no access. `kora-triggers` gains short-lived integration tokens narrowed to the feedback permissions. A person who presses a button acts only within the run scope their own grants hold. The Slack connection serves the mint only and classifies no agent request.
*   **How does it connect?** `kora-triggers` becomes the second caller of the egress gateway's mint endpoint. It gains egress to the provider API and calls it with the minted token through the declared-endpoint client. No new pod holds a long-lived provider credential.

### Goals

*   A delivery that starts or joins runs shows their state on its origin until the runs end.
*   Each GitHub pull request event gives one check run per agent, usable as a required check.
*   A linked tenant member with the run scopes stops or re-runs a run from its check.
*   Provider logic for feedback lives in the integration package.
*   A failed write never changes a run and records an event.

### Non-Goals

*   Feedback on a delivery that started or joined no run.
*   A per-trigger switch.
*   A check verdict set by the agent.
*   A status comment edited in place on a pull request.
*   Feedback for Plane, GitLab and Atlassian.
*   A token issued for the person who pressed a button.

---

## Decision Drivers

*   Every trigger on an integration gives the same feedback with no trigger setup.
*   A new integration adds feedback in its own package.
*   No new pod mounts a long-lived provider credential, and the egress gateway gains no proxy path for a platform component.
*   A person who presses a button reaches nothing beyond their own run scope.
*   Feedback never delays, fails or holds a run.

---

## Considered Options

### Decision 1: Where Feedback Lives

*   **Option A (chosen):** `Feedback` is a capability on `integrations.Definition`. The integration package reads the origin from an event and writes a run state to it. `kora-triggers` records the origin with the delivery at ingest and follows the run's events on the spine.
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

*   **Option A (chosen):** A delivery gets feedback when it started or joined a run, or when a coalescing window folded it into a delivery that did.
*   **Option B (rejected):** Denied and unmatched deliveries also get feedback. A reaction on every message the bot sees would tell senders which triggers exist and which senders a restriction refuses.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A.

### Architecture

```
  GitHub / Slack ──webhook──► kora-triggers ingest ──► delivery + origin row
                                                            │
  kora-agents ──run events──► kora-events ──stream──► feedback follower
                                                            │ desired state
                                                            ▼
                                                    feedback writer
                                       mint │                    │ write
                                            ▼                    ▼
                                     egress gateway       GitHub / Slack API
```

### 1. The Feedback Capability

`Definition` gains a `Feedback` field that GitHub and Slack implement. A nil `Feedback` means the integration writes nothing back.

```go
// Feedback writes the state of a delivery's runs to the item the event came from.
type Feedback interface {
	// Origin reads the item a delivery came from. ok is false for an event
	// that gets no feedback.
	Origin(eventType string, doc any) (origin Origin, ok bool)
	// Report writes state to origin and returns origin with the ids it created.
	Report(ctx context.Context, w Writer, origin Origin, state OriginState) (Origin, error)
	// Permissions are the permissions the minted token asks for, or nil.
	Permissions() map[string]string
}

// Origin is the item an event came from.
type Origin struct {
	// Kind is OriginCheck for a pull request and OriginReaction for a message.
	Kind OriginKind
	// Subject identifies the item across deliveries, such as a pull request.
	Subject string
	// Fields are the provider's ids: repository, head sha, comment id,
	// channel, message ts and sender.
	Fields map[string]string
	// Thread identifies the conversation the item is in, or "". The origins
	// of one thread share the message about each run.
	Thread string
	// Created are the ids Report created on the item, keyed by the
	// integration: a check run id per agent, a reaction id.
	Created map[string]string
}

// OriginState is what Report writes.
type OriginState struct {
	Runs []RunState
	// SupersededBy is the head sha of a newer push, or "".
	SupersededBy string
	// SupersededAgents are the agents whose check runs the newer push
	// replaced. Report writes nothing more to their check runs.
	SupersededAgents []string
}

// RunState is one run of the origin.
type RunState struct {
	RunID   string
	Agent   string
	URL     string
	Phase   Phase   // queued, working, waiting, ended
	Outcome Outcome // success, failure, action_required, cancelled
	Summary string
	Cost    string
}

// Writer is how Report reaches the provider.
type Writer struct {
	Token  string
	APIURL string
	// Client is address-checked for the integration's namespace and pins.
	Client *http.Client
	// Product is the product name that text on the item starts with.
	Product string
}

// FeedbackActions is implemented by a Feedback whose origin carries buttons.
type FeedbackActions interface {
	// Action reads a button press. ok is false for every other event.
	Action(eventType string, doc any) (action Action, ok bool)
	// Check reads the check run or check suite an event is about. ok is
	// false for every other event.
	Check(eventType string, doc any) (ref CheckRef, ok bool)
}

// CheckRef is the check run or check suite an event is about. ExternalID
// is set for a check run and Suite for a check suite.
type CheckRef struct {
	ExternalID string
	Suite      string
}

// Action is a press of Stop or Re-run.
type Action struct {
	Kind ActionKind // stop, rerun
	// Target is the external id kora set on the item.
	Target string
}
```

`Report` uses the provider's typed client in `backend/internal/platform/clients/github` or `backend/internal/platform/clients/slack` over `Writer.Client`. The contract package holds no provider code.

### 2. Origin on the Delivery

`fanOut` calls `Feedback.Origin` after `identifySender` for a delivery of a source with an `integration` whose registry entry has `feedback` true. It writes the origin row in the transaction that enqueues the delivery's first fire. A delivery that enqueues no fire stores no origin.

```sql
CREATE TABLE trigger_feedback_origins (
    id TEXT NOT NULL,
    tenant_id TEXT NOT NULL,
    delivery_id TEXT NOT NULL,
    integration TEXT NOT NULL,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    subject TEXT NOT NULL,
    origin JSONB NOT NULL,
    desired JSONB,
    reported JSONB,
    attempts INTEGER DEFAULT 0 NOT NULL,
    due_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT trigger_feedback_origins_pkey PRIMARY KEY (id),
    CONSTRAINT trigger_feedback_origins_kind_check CHECK (kind IN ('check', 'reaction')),
    CONSTRAINT trigger_feedback_origins_delivery_id_fkey FOREIGN KEY (delivery_id) REFERENCES trigger_deliveries(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX idx_trigger_feedback_origins_delivery ON trigger_feedback_origins (delivery_id);
CREATE INDEX idx_trigger_feedback_origins_subject ON trigger_feedback_origins (tenant_id, integration, subject);
CREATE INDEX idx_trigger_feedback_origins_due ON trigger_feedback_origins (due_at) WHERE due_at IS NOT NULL;
```

*   `origin` holds `Fields`, `Thread` and `Created`. `desired` is the `OriginState` the writer sends next, and `reported` is the last one sent.
*   Delivery retention deletes the origin with its delivery.
*   A redelivery and a Re-run store a new origin for the new delivery.

### 3. Following Runs

A second `EventConsumer` in `kora-triggers` follows `agents.run.*` events with its own advisory lock key and its own cursor table, `trigger_feedback_cursor`. A slow provider never holds the event trigger consumer.

The origins of a run are:

*   The delivery in the event's `RunPayload.DeliveryID`.
*   Deliveries with a `dispatched` or `joined` row for the run.
*   Reaction origins of deliveries that a coalescing window folded into one of them. The follower follows `superseded_by` through every step of the chain. It reads only the `superseded` rows of deliveries with a `trigger_delivery_keys` row for that trigger. A delivery that the `replace` overflow mode displaced is not an origin of the run.

For each run event the follower updates the run's `RunState` in each origin's `desired`, sets `due_at` to now and advances its cursor. The follower reads the `agents.run` category only, and a new cursor stores the head of the event log before the first event. The internal stream opens a live stream with a frame that carries only its start position as `id`.

`kora-triggers` also schedules an origin itself when it writes the `dispatched` or `joined` row. The run's events can reach the follower before that row exists. A joined delivery takes the run's current state from `GetRun`. A message that joins a working run causes no state change, and this write gives the joined origin its first reaction.

The follower reads the run's summary and cost from `kora-agents` through a new `GetRun` method on the agents client when the run ends and on `agents.run.summarized`. The run page URL comes from the console URL that the chart renders into `kora-triggers`' config.

Each run event sets the run's `Phase` and `Outcome`:

*   **`created`:** The phase is queued.
*   **`started` and `resumed`:** The phase is working and the turn's outcome resets to success.
*   **`errored`:** The turn's outcome becomes failure and the follower schedules no write.
*   **`guardrail_paused`:** The turn's outcome becomes action_required and the follower schedules no write.
*   **`idle`:** The phase is waiting and the outcome is the turn's outcome.
*   **`completed`:** The phase is ended and the outcome is the turn's outcome.
*   **`failed`:** The phase is ended and the outcome is failure.
*   **`budget_exhausted`:** The phase is ended and the outcome is action_required.
*   **`terminated`:** The phase is ended and the outcome is cancelled.

An idle run ends when its idle timeout expires and records `agents.run.completed`. A person can also terminate it.

A reaction origin carries one reaction for all its runs. The first matching rule sets the origin's reaction state:

1.  **Working:** Any run is queued or working.
2.  **Failed:** Any run has outcome failure or action_required, whether it ended or waits for a reply.
3.  **Waiting:** Any run is waiting.
4.  **Succeeded:** Every run ended with outcome success or cancelled.

Each provider shows the state with one reaction:

*   **GitHub:** `eyes` for working, `rocket` for waiting and succeeded, and `confused` for failed.
*   **Slack:** `eyes` for working, `hourglass_flowing_sand` for waiting, `white_check_mark` for succeeded and `x` for failed.

Report removes the reaction it created, by the id or name in `Created`, before it adds the next.

### 4. Writes, Retries and Failures

A writer loop in each `kora-triggers` replica claims origins whose `due_at` has passed with `FOR UPDATE SKIP LOCKED`. For each origin it:

1.  Mints a token for the integration's connection.
2.  Calls `Feedback.Report` with `desired`.
3.  Stores the returned `Created` ids, copies `desired` to `reported` and clears `due_at`.

*   Writes for one origin run one at a time. A newer state replaces an unsent one, and the writer sends only the latest.
*   A newer state ends a retry's backoff: the origin is due now with a fresh attempt count. A newer state that arrives during a write is due when the write is recorded.
*   A rate limit, a 5xx, a network failure or a timeout retries after the provider's `Retry-After` or with exponential backoff from 10 seconds, up to 6 attempts. A Slack network failure retries on the same terms.
*   A mint that fails with a 5xx, a network failure or a timeout retries on the same terms. A mint refused with a 4xx does not retry.
*   A provider 4xx other than a rate limit does not retry.
*   A write that fails for good clears `due_at`. The next run event schedules the origin again.
*   A settled state retries a rate limit, a 5xx, a network failure or a timeout past 6 attempts, with backoff capped at 30 minutes, until it is written or the origin is deleted with its delivery. A check origin is settled when every run is waiting or ended, and a reaction origin when every run ended. A 4xx other than a rate limit still does not retry.
*   The writer reads the registry entry's `feedback` before each write and drops the write when it is false.
*   No run state, run transition or dispatch waits on a write or reads its result.
*   Each write logs the integration, the origin and the run, and never the token.

Each write records `triggers.feedback.write.v1` on the spine. The event carries the integration, the provider, the delivery, the run, the target (`check_run`, `reaction` or `message`) and an outcome of `written` or `failed`. A failed write adds a reason from `permission_denied`, `not_found`, `rate_limited`, `mint_failed` and `upstream_error`.

### 5. GitHub

`Feedback.Origin` reads these events:

*   **`pull_request` and `pull_request_review`:** A check origin on `pull_request.head.sha`. The subject is the repository id and the pull request number.
*   **`issues`:** A reaction origin on the issue.
*   **`issue_comment`:** A reaction origin on the comment.
*   **`pull_request_review_comment`:** A reaction origin on the review comment.

Every other event has no origin.

**Check runs:** A check origin gets one check run per agent, and runs of one agent from one origin share that check run.

*   The name is `<product> / <agent>` with the product name from `internal/platform/brand` (e.g., `kora / code-reviewer`).
*   `details_url` is the run page and `external_id` is `<origin id>/<run id>`.
*   Status follows the phase: queued to `queued`, working to `in_progress`, waiting to `completed` with the outcome's conclusion, ended to `completed` with the outcome's conclusion.
*   The conclusions are `success`, `failure`, `action_required` and `cancelled`. `output.summary` carries the run's summary, its cost and the run link.
*   While the run works, the check run carries one action: label "Stop run", identifier `stop`.

**Supersede:** When a check origin first reports a run for an agent, every older origin on another commit with the same subject and a check run for that agent that is not completed gets that check run completed `skipped` with the summary "Superseded by `<sha>`". Later events of the older run write nothing to that check run. A check origin that a coalescing window folded into a newer delivery gets no check run, and the newest delivery's sha carries the agent's check.

**Permissions:** `Feedback.Permissions` returns `checks: write`, `issues: write` and `pull_requests: write`. The GitHub App needs these permissions and a subscription to `check_run` events. An `Integration` that declares a `spec.github.permissions` ceiling must include them.

**Own checks:** A `check_run` or `check_suite` delivery about a check run that a feedback origin created matches no trigger.

### 6. Slack

`Feedback.Origin` reads `mention` and `direct_message` deliveries into a reaction origin on the message's channel and `ts`, with the sender and the thread in its fields. A reply in a thread is an origin of its own.

*   When the state changes, Report removes the emoji it added last with `reactions.remove` and adds the new one with `reactions.add`. Slack's `no_reaction` on the removal and `already_reacted` on the addition count as success.
*   `Thread` is the team, the channel and the thread's root `ts`. A message outside a thread is the root of its own.
*   On each write, Report finds the runs that are past queued and have no link yet. It posts the sender one `chat.postEphemeral` in the thread with one line per such run: "Follow the `<agent>` run in `<product>`." with the run link. `Created` records the link of each run it named.
*   A thread gets one link per run. Before Report, the writer copies into the origin's `Created` the `message/<run>` keys of the other origins of the same tenant, integration and `Thread`. A reply that joins a run whose link the thread already has posts no link. A reply that starts a new run posts that run's link.

### 7. Credentials

**Mint caller:** The mint endpoint admits two system callers, `tool-gateway` and `kora-triggers`. `kora-egress-gateway-mint` admits `<trustDomain>/system/kora-triggers` beside the tool gateway. Two NetworkPolicies open the admin port between `kora-triggers` and the egress gateway: `allow-triggers-egress-gateway-mint` on the egress gateway and `allow-triggers-mint-egress` on `kora-triggers`. `kora-triggers` calls the endpoint through the typed client in `backend/internal/platform/clients/egressgateway` with its own system token.

**Provider egress:** `kora-triggers` joins the workloads that `allow-external-https` admits on port 443. The existing ServiceEntries for `api.github.com` and `slack.com` cover its calls on a `REGISTRY_ONLY` mesh. With `integrations.allowInNamespaceProviderEndpoints` on, the chart adds a NetworkPolicy for `kora-triggers` egress to tenant namespaces and a `Sidecar` entry for tenant Services, beside the ones identity and the egress gateway have.

**Narrowed mint:** The request body gains an optional `permissions` map. The GitHub App adapter asks GitHub for those permissions and refuses with 409 a permission above the connection's ceiling. A connection with no ceiling sends the list and GitHub refuses a permission the installation lacks. The cache key holds the permission list.

**Per-caller binding:** The mint endpoint binds each caller to the adapters and permissions it may mint. Any other request gets 403.

*   The tool gateway mints a `github_app` connection at its whole ceiling, with no `permissions` map. It cannot mint a `slack_bot` connection.
*   `kora-triggers` mints a `slack_bot` connection. It mints a `github_app` connection only with a non-empty `permissions` map whose keys are drawn from `checks`, `issues` and `pull_requests` and whose values are all `write`.

**Slack connection adapter:** A new adapter type `slack_bot` serves a Slack integration's connection.

*   The Slack definition gains `Credentials`. It projects a `Connection` with adapter `slack_bot`, the Secret key in `slack.botTokenRef` and no base host. It projects no connection when the integration sets no bot token.
*   The connection has no base host. The host conflict rule refuses two connections on one host unless both are `github_app`, and an agent call to `slack.com` would select a connection that refuses every request.
*   `MintStandalone` returns the bot token from the Secret. The response carries no expiry.
*   `Classify` refuses every agent request. An agent reaches Slack only through the Slack MCP server.
*   The ValidatingAdmissionPolicy `kora-integration-children` refuses a `slack_bot` `Connection` without an `Integration` owner. It applies the rule it applies to a `github_app` connection.
*   The tool gateway keeps sending the bot token through the static header path.

**API endpoint:** `kora-triggers` mounts the `kora-integrations` ConfigMap. Each registry entry gains `feedback` and `api_url`. `api_url` is the integration's API base URL after its declared override. `Writer.Client` comes from `NewDeclaredEndpointClient` with the entry's namespace and `endpoint_pins`.

### 8. The Feedback Setting

`Integration.spec` gains `feedback.enabled`, a boolean with the default true.

```yaml
spec:
  provider: github
  feedback:
    enabled: false
```

The operator writes the value to the registry entry as `feedback`. A provider whose definition has no `Feedback` ignores the setting. Turning feedback off stops new origins and every write that has not been sent.

### 9. Stop and Re-run

A press reaches `kora-triggers` as a `check_run` delivery on the integration's trigger source. `FeedbackActions.Action` reads `requested_action` with identifier `stop` as Stop and `rerequested` as Re-run. The target is the check run's `external_id`.

`kora-triggers` handles a press in this order:

1.  It loads the origin from the target and requires that the origin belongs to the source's tenant and integration. The check run id in the event must equal a check run id that the origin's `Created` holds. A delivery whose target fails either check is not a press, and it matches triggers as any `check_run` delivery does.
2.  It acts on a press at the delivery's first arrival only. A repeated delivery of a press does nothing.
3.  It requires the run to be one of the origin's runs. A press on another run is refused as `refused_not_found`.
4.  It resolves the presser through identity's resolve endpoint and stores the result on the delivery. A press matches no trigger, and the press path calls the endpoint itself. It requires `sender_match` `link`, and refuses an email match or no match as `refused_unlinked`.
5.  It requires the linked person to be a member of the tenant: a profile, and a live session with a refresh token in the tenant. A person without them is refused as `refused_forbidden`.
6.  It builds claims for the linked user from the subject, the tenant and the user's `roles`. Identity's resolve response gains `roles` from `user_profiles` and the membership result.
7.  It evaluates `agents:runs:<slug>:write` for the run's agent with its policy evaluator. A Re-run fires the trigger as it is now. It also needs that scope for every agent the trigger can start, each candidate of a routed trigger included, and the presser must pass the trigger's sender restriction. A denial is refused as `refused_forbidden`.
8.  **Stop:** It terminates the run through a new `TerminateRun` method on the agents client with the token of the trigger that started the run. The run's `agents.run.terminated` event completes the check run `cancelled`.
9.  **Re-run:** It replays the run's delivery to the trigger that started the run only. The new delivery records the presser as its sender and the root of the original's redelivery chain as `redelivery_of`. The new run gets its own check run on the same sha. The Re-run fails and starts nothing when the delivery's payload is purged, the delivery arrived on another source or before the source's current signing secret, or the redelivery budget of the chain is spent. A replay is recorded as `rerun_no_run` unless the trigger dispatched or joined a run for it or queued its fire. A trigger that a person turned off, an auto-paused trigger and a match condition that now excludes the event start no run.

A refusal writes nothing to GitHub. Every press on a check run that kora created records `triggers.feedback.action.v1` with the presser as the event's actor. The event carries the integration, the run, the presser's external id and user id, the action and an outcome from `stopped`, `rerun`, `rerun_no_run`, `refused_unlinked`, `refused_forbidden`, `refused_not_found` and `failed`.

### Rationale

None at this time.

---

## Validation

Unit tests cover:

*   The origin of each GitHub and Slack event, and no origin for other events.
*   The phase and outcome of each run event, including an errored turn and a guardrail pause before idle.
*   The reaction for each mix of run states on GitHub and Slack, including a waiting run whose turn errored.
*   One Slack run link per run per thread: a reply that joins a linked run posts nothing, and a reply that starts a new run posts its link.
*   The check run status, conclusion, action and summary for each phase.
*   Supersede on a new push, and no write to a superseded check run.
*   Retries on a rate limit and a 5xx, no retry on another 4xx, and the write event for each outcome.
*   The origin lookup through a coalescing chain, and no origin from a `replace` overflow row.
*   Stop and Re-run with a linked person with and without the run scope, a linked person with no live session, an unlinked person and a foreign target.
*   A Re-run refused for an agent of the trigger the presser cannot run, and for a presser the trigger's sender restriction excludes.
*   The mint refusal of a caller other than the tool gateway and `kora-triggers`, and of a permission above the ceiling.

`TestPostgres_*` tests cover the origin lookup through `dispatched`, `joined` and `superseded` rows, the writer claim, and the replacement of an unsent state.

The local cluster checks use a stand-in provider reached through `spec.endpoints.api`:

*   A pull request delivery creates one check run per agent that moves from `queued` to `completed`.
*   A comment delivery gets `eyes` and then `rocket`.
*   A Slack mention gets `eyes`, `hourglass_flowing_sand` and `white_check_mark`, and one ephemeral message.
*   A stand-in that answers 500 leaves the run unchanged and records `triggers.feedback.write.v1` with outcome `failed`.
*   `spec.feedback.enabled: false` writes nothing.

---

## Consequences

### Positive

*   The chat trigger acknowledgement needs no prompt and no MCP grant.
*   A branch protection rule can require an agent's check.
*   The follower and the writer in `kora-triggers` serve every integration that implements `Feedback`.

### Negative

*   A GitHub item shows `rocket` for success and `confused` for failure.
*   A check passes while its run waits for a reply, unless the turn errored or the loop guard paused it. A pull request can merge before the agent's follow-up.
*   A press carries the trigger's token to `kora-agents`. The presser's grants decide whether kora sends the call, and `kora-agents` checks the trigger's grants.
*   The egress gateway's mint endpoint returns credentials to a second service. Its safety rests on the caller list, the per-caller binding and the mesh policy.
*   The mint request body names the tenant. An admitted caller can mint for any tenant's integration connection within its binding. The tool gateway shares this limit.
*   `kora-triggers` holds provider tokens in memory for the length of a write.
*   A Slack integration projects a `Connection` that appears in the connection catalog with no actions.
*   Each run state change costs one or two provider API calls against the App's or bot's rate limit.
*   A button press uses the roles of the presser's last sign-in.
*   A superseded run keeps running after its check run is skipped.
*   A `check_run` or `check_suite` trigger never fires for kora's own check runs.
*   An admin adds `checks: write` and the `check_run` subscription to the GitHub App. Until then, check run writes fail and record events.
*   Feedback is on for every existing integration once the feature ships.

### Neutral

*   Agents keep replying through their MCP tools.
*   A resumed run updates its completed check run in place back to `in_progress`. Spike item S1 stays open: whether GitHub accepts that update. If GitHub refuses it, a resumed run creates a new check run with the same name on the same sha.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the `Definition` contract this extends, the mint endpoint and the registry file. The Slack connection adapter non-goal is superseded in part.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): the sender resolution the buttons rely on.
*   [Chat Command Triggers](2026-10-20-chat-command-triggers.md): superseded in part.
*   [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md) and [Trigger Routing](2026-10-19-trigger-routing.md): the `superseded` and `joined` rows an origin follows.
*   [Event Spine](2026-11-06-event-spine.md): the run events the follower reads.

---

## References

*   [GitHub REST API: check runs](https://docs.github.com/en/rest/checks/runs)
*   [GitHub REST API: reactions](https://docs.github.com/en/rest/reactions/reactions)
*   [Slack reactions.add](https://docs.slack.dev/reference/methods/reactions.add)
*   [Slack chat.postEphemeral](https://docs.slack.dev/reference/methods/chat.postEphemeral)
