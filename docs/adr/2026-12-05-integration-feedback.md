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
*   **Run events:** The run events in `backend/internal/platform/events/catalog.go` include `agents.run.created`, `started`, `resumed`, `idle`, `completed`, `failed`, `budget_exhausted`, `terminated`, `errored`, `guardrail_paused` and `summarized`. `agents.run.errored` records a turn that ended in an error while the run continued. `RunPayload` carries the run id, the agent slug, the state, the trigger and the delivery that started the run, and carries no summary, no cost and no outcome of a turn. kora-agents stores no outcome of a turn on the run.
*   **Spine consumer:** `kora-triggers` reads the event log through `EventConsumer` (`backend/internal/triggers/consumer.go`). One replica at a time holds the consumer's advisory lock, and the cursor sits in `trigger_event_cursor`.
*   **Deliveries:** `trigger_delivery_runs` records each trigger outcome of a delivery with its `run_id`. The `dispatched` row is written after `StartRun` returns (`backend/internal/triggers/service_ingest.go`). A delivery replaced by a newer fire gets a `superseded` row whose `superseded_by` names the replacing delivery. The `replace` overflow mode writes the same row for an unrelated waiting fire (`backend/internal/triggers/admission.go`). A coalescing trigger records each delivery's key in `trigger_delivery_keys`, and a third fire in one window replaces the second ([Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md)). A routed delivery that joins a run gets a `joined` row with that run ([Trigger Routing](2026-10-19-trigger-routing.md)).
*   **Senders:** For a delivery that matched a trigger, `kora-triggers` resolves the sender through identity's `POST /identity/internal/integration-links/resolve` (`addMatchedContext` in `backend/internal/triggers/service_ingest.go`) and stores `sender_user_id` and `sender_match` on the delivery ([Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md)). `user_profiles` stores each person's `roles` from their last sign-in.
*   **Run scopes:** `agents:runs:<slug>:write` covers starting, messaging and terminating runs of one agent (`backend/cmd/kora-agents/main.go`). `kora-triggers` holds a policy evaluator (`policy.NewEvaluator` in `backend/cmd/kora-triggers/main.go`).
*   **Idle runs:** A run that waits for a reply ends when its session's idle timer fires (`backend/internal/agents/sessionmanager/session.go`). The session then closes on purpose and `CompleteRun` moves the run from idle to completed. A trigger run takes the trigger's `idle_timeout_secs` or the chart's `agents.idleTimeout.triggerSecs` (300 seconds), and a person's message moves it to the agent's own or the manual timeout (`backend/internal/agents/idle_timeout.go`).
*   **Registry:** The operator writes `integrations.json` in the `kora-integrations` ConfigMap that `kora-agents` and identity mount. An entry carries `namespace`, `connection` and `endpoint_pins`.
*   **Network:** `default-deny-all` in `charts/kora/templates/platform/netpols.yaml` denies egress, and `allow-external-https` admits port 443 for a fixed list of workloads without `kora-triggers`. The chart registers `api.github.com` and `slack.com` in ServiceEntries for a `REGISTRY_ONLY` mesh (`charts/kora/templates/platform/serviceentries.yaml`).
*   **Typed clients:** `backend/internal/platform/clients/github` and `backend/internal/platform/clients/slack` call the provider APIs, and `backend/internal/platform/clients/egressgateway` calls the mint endpoint. `NewDeclaredEndpointClient` in `backend/internal/platform/clients/httpclient/declared.go` returns an address-checked client for a declared endpoint.

Provider facts:

*   **GitHub checks:** Only a GitHub App can write check runs. A check run carries `status`, `conclusion`, `details_url`, `external_id`, `output` and up to three `actions`. An action's `label` and `identifier` are at most 20 characters and its `description` at most 40. GitHub lists the check runs of a commit by name. GitHub sends `check_run` with `requested_action` when a person presses an action and `rerequested` when a person re-runs the check. The GitHub documentation does not state whether a completed check run can move back to `in_progress`.
*   **GitHub reactions:** A reaction's `content` is one of `+1`, `-1`, `laugh`, `confused`, `heart`, `hooray`, `rocket` and `eyes`. GitHub has no check mark and no cross mark reaction. GitHub returns the existing reaction when the App adds a content it already added.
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
*   A new integration adds feedback in its own package, and `kora-triggers` holds no provider field name.
*   No new pod mounts a long-lived provider credential, and the egress gateway gains no proxy path for a platform component.
*   A person who presses a button reaches nothing beyond their own run scope.
*   Feedback never delays, fails or holds a run.
*   Feedback adds no consumer, no cursor and no change to the event stream.

---

## Considered Options

### Decision 1: Where Feedback Lives

*   **Option A (chosen):** `Feedback` is a capability on `integrations.Definition`. The integration package reads the origin from an event, renders the state of the origin's runs to it and reads events about what it wrote. `kora-triggers` stores the origin with the delivery, follows the runs and authorizes button presses through generic seams.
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

### Decision 5: How Writes Are Scheduled

*   **Option A (chosen):** Each change of a run marks its origins due, and one writer renders each due origin from the current state of its runs with idempotent writes. The writer runs under the existing event consumer's lock, and a failed write is tried again by a sweep one minute later.
*   **Option B (rejected):** A write queue with its own event consumer, its own cursor table and a change to the kora-events stream. The queue stores a desired and a reported state per origin, and each replica claims origins under a lease with attempt counts and exponential backoff. The second consumer, the stream change, the leases and the attempt tiers add state and failure modes that re-rendering with idempotent writes does not need.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A.

### Architecture

```
  GitHub / Slack ──webhook──► kora-triggers ingest ──► delivery + origin row
                                                            ▲ mark due
  kora-agents ──run events──► kora-events ──stream──► event consumer
                                                            │ sweep under the consumer's lock
                                                            ▼
                                                      render due origins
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
	// Every write is idempotent. related are the other origins of the same subject.
	Render(ctx context.Context, w Writer, origin Origin, runs []RunView, related []Origin) (State, error)
	// Permissions are the permissions the minted token asks for, or nil.
	Permissions() map[string]string
}

// Origin is the item an event came from.
type Origin struct {
	ID        string
	Subject   string            // groups origins across deliveries: a pull request, a chat thread
	Target    string            // what the writes change, for the write events
	Fields    map[string]string // the provider's ids the writes need
	State     State             // what Render kept on the origin
	CreatedAt time.Time
}

// State is what an integration keeps on an origin between renders.
type State map[string]string

// RunView is one run of an origin as Render shows it.
type RunView struct {
	RunID, Agent, URL string
	Phase             Phase   // queued, working, waiting, ended
	Outcome           Outcome // success, failure, action_required, cancelled
	Summary, Cost     string
	Folded            bool // a run a coalescing window folded the origin's delivery into
}

// Interactions is implemented by a Feedback whose provider sends events about
// the items Render wrote.
type Interactions interface {
	// Interaction reads an event about an item Render may have written.
	Interaction(eventType string, doc any) (interaction Interaction, ok bool)
	// Owns reports whether the interaction is about an item Render wrote to origin.
	Owns(origin Origin, interaction Interaction) bool
}

// Interaction is an event about an item Render wrote.
type Interaction struct {
	Origin  string          // the origin the item names, or ""
	Subject string          // the subject the item can be on, when Origin is ""
	Item    string          // the provider's id of the item
	Run     string          // the run the item names, or ""
	Kind    InteractionKind // "", stop, rerun
	Actor   string          // the provider's id for the account that acted
}
```

`Writer` carries the minted token, the API base URL, the address-checked `*http.Client` and the product name. `Render` uses the provider's typed client in `backend/internal/platform/clients/github` or `backend/internal/platform/clients/slack` over `Writer.Client`. The contract package holds no provider code, and `backend/internal/triggers` holds no provider field name and no query on a provider key.

### 2. Origin on the Delivery

`fanOut` calls `Feedback.Origin` after `identifySender` for a delivery of a source with an `integration` whose registry entry has `feedback` true. It stores the origin, due at once, after admission queues the delivery's first fire. A delivery that queues no fire stores no origin.

```sql
CREATE TABLE trigger_feedback_origins (
    id TEXT NOT NULL,
    tenant_id TEXT NOT NULL,
    delivery_id TEXT NOT NULL,
    integration TEXT NOT NULL,
    subject TEXT NOT NULL,
    target TEXT NOT NULL,
    fields JSONB NOT NULL,
    state JSONB DEFAULT '{}' NOT NULL,
    turns JSONB DEFAULT '{}' NOT NULL,
    last_written JSONB,
    next_attempt_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT trigger_feedback_origins_pkey PRIMARY KEY (id),
    CONSTRAINT trigger_feedback_origins_delivery_id_fkey FOREIGN KEY (delivery_id) REFERENCES trigger_deliveries(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX idx_trigger_feedback_origins_delivery ON trigger_feedback_origins (delivery_id);
CREATE INDEX idx_trigger_feedback_origins_subject ON trigger_feedback_origins (tenant_id, integration, subject);
CREATE INDEX idx_trigger_feedback_origins_due ON trigger_feedback_origins (next_attempt_at) WHERE next_attempt_at IS NOT NULL;
CREATE INDEX idx_trigger_delivery_runs_run ON trigger_delivery_runs (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX idx_trigger_delivery_runs_superseded_by ON trigger_delivery_runs (superseded_by) WHERE superseded_by IS NOT NULL;
```

*   `state` is the integration's `State`. `kora-triggers` stores it and never reads a key of it.
*   `turns` holds, per run, the outcome of a last turn that failed or needs attention.
*   `last_written` holds the run views of the last successful render, and `next_attempt_at` is when the writer renders the origin next.
*   Delivery retention deletes the origin with its delivery.
*   A redelivery and a Re-run store a new origin for the new delivery.

### 3. Following Runs

The existing `EventConsumer` follows the runs. Its handler marks the run's origins due before it matches event triggers, and the cursor advances after both. An origin is due when `next_attempt_at` is set and has passed.

The origins of a run are:

*   The delivery in the event's `RunPayload.DeliveryID`.
*   Deliveries with a `dispatched` or `joined` row for the run.
*   Deliveries that a coalescing window folded into one of them. The lookup follows `superseded_by` through every step of the chain. It reads only the `superseded` rows of deliveries with a `trigger_delivery_keys` row for that trigger. A delivery that the `replace` overflow mode displaced is not an origin of the run.

Each run event records the outcome of the run's last turn:

*   **`started` and `resumed`:** The outcome is cleared.
*   **`errored`:** The outcome becomes failure.
*   **`guardrail_paused`:** The outcome becomes action_required.

`created`, `idle`, `completed`, `failed`, `budget_exhausted`, `terminated` and `summarized` mark the origins due with no change to the outcome. `kora-triggers` also marks the run's origins due when it writes the `dispatched` or `joined` row. The run's events can reach the consumer before that row exists, and a joined run may record no event after it.

### 4. Rendering, Writes and Retries

The replica that holds the event consumer's advisory lock runs the sweep beside the stream. Every two seconds it reads up to 20 due origins and renders them one at a time. It stops when the lock is lost, and the lock is released after the sweep returns.

For each origin the sweep:

1.  Reads the origin's runs: the runs of its delivery's `dispatched` and `joined` rows, and the runs of the deliveries a coalescing window folded it into, marked `Folded`.
2.  Reads each run's agent, state, summary and cost from kora-agents through `GET /internal/runs/{id}/feedback` (the `GetRun` method of the agents client). The endpoint admits only the `kora-triggers` system caller and answers 404 for a run of another tenant.
3.  Builds each `RunView`. The run page URL comes from the console URL that the chart renders into `kora-triggers`' config.
4.  Settles the origin with no write when the views equal `last_written`.
5.  Mints a token for the integration's connection and calls `Render` with the views and the other origins of the subject.
6.  Stores the returned `State`, and stores the views in `last_written` when `Render` succeeded.

The run's state sets the view's phase and outcome:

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

*   **GitHub:** `eyes` for working, `rocket` for waiting and succeeded, and `confused` for failed.
*   **Slack:** `eyes` for working, `hourglass_flowing_sand` for waiting, `white_check_mark` for succeeded and `x` for failed.

Every provider write is idempotent. A write either finds what kora wrote before and updates it, or repeats a write whose second effect is none. A render that fails part way returns the `State` it kept, and the next render continues from it.

Failures follow these rules:

*   A rate limit, a 5xx, a network failure, a timeout and a mint that fails with a 5xx set `next_attempt_at` one minute later. The sweep renders the origin again from the current state of its runs.
*   A provider 4xx other than a rate limit, and a mint refused with a 4xx, clear `next_attempt_at`. The next change of one of the origin's runs marks it due again.
*   A failed read from kora-agents is tried again one minute later and records no write event.
*   A run change during a render keeps the origin due. The write record changes `next_attempt_at` only while it holds the value the sweep read.
*   An origin stops retrying when retention deletes its delivery.
*   The sweep reads the registry entry's `feedback` before each render, and an origin of an integration with feedback off settles with no write.
*   No run state, run transition or dispatch waits on a write or reads its result.
*   Each write logs the integration, the origin and the runs, and never the token.

Each render records `triggers.feedback.write.v1` on the spine for each run whose view changed. The event carries the integration, the provider, the delivery, the run, the origin's target and an outcome of `written` or `failed`. A failed write adds a reason from `permission_denied`, `not_found`, `rate_limited`, `mint_failed` and `upstream_error`.

### 5. GitHub

`Feedback.Origin` reads these events:

*   **`pull_request` and `pull_request_review`:** A check origin on `pull_request.head.sha` with target `check_run`. The subject is the repository id and the pull request number.
*   **`issues`:** A reaction origin on the issue.
*   **`issue_comment`:** A reaction origin on the comment.
*   **`pull_request_review_comment`:** A reaction origin on the review comment.

Every other event has no origin.

**Check runs:** A check origin gets one check run per agent, and runs of one agent from one origin share that check run.

*   The name is `<product> / <agent>` with the product name from `internal/platform/brand` (e.g., `kora / code-reviewer`).
*   `details_url` is the run page, and `external_id` is `<origin id>/<run id>` of the working run, or of the latest run when none works.
*   A check run with no id in the origin's `State` is looked up by its name on the head commit with an external id that starts with the origin's id. Render creates the check run when none matches and updates it in place after that.
*   Status follows the phase: queued to `queued`, working to `in_progress`, waiting to `completed` with the outcome's conclusion, ended to `completed` with the outcome's conclusion.
*   The conclusions are `success`, `failure`, `action_required` and `cancelled`. `output.summary` carries the run's summary, its cost and the run link.
*   While the run works, the check run carries one action: label "Stop run", identifier `stop`.
*   `State` keeps each agent's check run id and last status, and the check suite id from the create response.

**Supersede:** When a check origin writes an agent's check run, Render completes as `skipped` with the summary "Superseded by `<sha>`" every check run of that agent that is not completed on an older origin of the same pull request on another commit. It does this once per origin and agent and records it in `State`. An origin whose pull request has a newer origin on another commit with a check run for the agent writes nothing more to that agent's check run. A run that a coalescing window folded the delivery into gets no check run on the folded delivery's commit, and the newest delivery's sha carries the agent's check.

**Reactions:** When the reaction's state changes, Render removes the reaction it added by the id in `State` and adds the new one. A removal that GitHub answers with 404 counts as success.

**Permissions:** `Feedback.Permissions` returns `checks: write`, `issues: write` and `pull_requests: write`. The GitHub App needs these permissions and a subscription to `check_run` events. An `Integration` that declares a `spec.github.permissions` ceiling must include them.

**Own checks:** The GitHub definition implements `Interactions`. It reads a `check_run` event with an external id `<origin id>/<run id>` as an interaction with that origin, and owns it when the check run id is one the origin's `State` holds. It reads a `check_suite` event of a pull request as an interaction with the pull request's subject, and owns it when an origin of that subject holds the suite id. A delivery that the integration owns matches no trigger.

### 6. Slack

`Feedback.Origin` reads `mention` and `direct_message` deliveries into a reaction origin on the message's channel and `ts`, with the sender in its fields. The subject is the team, the channel and the thread's root `ts`. A message outside a thread is the root of its own. A reply in a thread is an origin of its own.

*   Render swaps the emoji with `reactions.remove` and `reactions.add`. Slack's `no_reaction` on the removal and `already_reacted` on the addition count as success.
*   On each render, Render finds the runs that are past queued and have no link in the thread yet. It posts the sender one `chat.postEphemeral` in the thread with one line per such run: "Follow the `<agent>` run in `<product>`." with the run link. `State` records the link of each run it posted.
*   A thread gets one link per run. Render reads the links the thread's other origins recorded from the related origins. A reply that joins a run whose link the thread already has posts no link. A reply that starts a new run posts that run's link.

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

**API endpoint:** `kora-triggers` mounts the `kora-integrations` ConfigMap and reads it through its own reader in `backend/internal/triggers/feedback.go`. Each registry entry gains `feedback` and `api_url`. `api_url` is the integration's API base URL after its declared override. `Writer.Client` comes from `NewDeclaredEndpointClient` with the entry's namespace and `endpoint_pins`.

### 8. The Feedback Setting

`Integration.spec` gains `feedback.enabled`, a boolean with the default true.

```yaml
spec:
  provider: github
  feedback:
    enabled: false
```

The operator writes the value to the registry entry as `feedback`. A provider whose definition has no `Feedback` ignores the setting. Turning feedback off stops new origins and every render that has not run.

### 9. Stop and Re-run

A press reaches `kora-triggers` as a `check_run` delivery on the integration's trigger source. The GitHub package reads it through `Interactions.Interaction`: `requested_action` with identifier `stop` is Stop, and `rerequested` is Re-run. The interaction carries the origin and the run from the check run's external id and the presser's account id. Authorization stays in `kora-triggers`.

`kora-triggers` handles a press in this order:

1.  It loads the origin the interaction names and requires that the origin belongs to the source's tenant and integration and that `Interactions.Owns` holds. A delivery that fails either check is not a press, and it matches triggers as any `check_run` delivery does.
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
*   The phase and outcome of each run state when the last turn failed and when it did not.
*   The reaction for each mix of run states on GitHub and Slack, including a waiting run whose turn errored.
*   One Slack run link per run per thread: a reply that joins a linked run posts nothing, and a reply that starts a new run posts its link.
*   The check run status, conclusion, action and summary for each phase.
*   A check run found by its name and external id after a lost create, and no create for it.
*   Supersede on a new push, no second supersede, and no write to a superseded agent's check run.
*   No render for runs equal to the last written ones.
*   A retry one minute later for a rate limit, a 5xx and an unavailable mint, no retry for another 4xx or a refused mint, and the write event for each outcome.
*   The origins each run event marks due.
*   An event about a check run or check suite kora wrote matching no trigger, and a copied external id matching as any other event.
*   Stop and Re-run with a linked person with and without the run scope, a linked person with no live session, an unlinked person and a foreign target.
*   A Re-run refused for an agent of the trigger the presser cannot run, and for a presser the trigger's sender restriction excludes.
*   The mint refusal of a caller other than the tool gateway and `kora-triggers`, and of a permission above the ceiling.

`TestPostgres_*` tests cover the origins a run event marks through `dispatched`, `joined` and `superseded` rows and none through a `replace` overflow row, the runs of an origin, the write record that keeps an origin due after a run change during its render, and the deletion of an origin with its delivery.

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
*   The event consumer and the sweep in `kora-triggers` serve every integration that implements `Feedback`.

### Negative

*   A GitHub item shows `rocket` for success and `confused` for failure.
*   A check passes while its run waits for a reply, unless the turn errored or the loop guard paused it. A pull request can merge before the agent's follow-up.
*   A press carries the trigger's token to `kora-agents`. The presser's grants decide whether kora sends the call, and `kora-agents` checks the trigger's grants.
*   The egress gateway's mint endpoint returns credentials to a second service. Its safety rests on the caller list, the per-caller binding and the mesh policy.
*   The mint request body names the tenant. An admitted caller can mint for any tenant's integration connection within its binding. The tool gateway shares this limit.
*   `kora-triggers` holds provider tokens in memory for the length of a write.
*   A Slack integration projects a `Connection` that appears in the connection catalog with no actions.
*   Each render reads every run of the origin from `kora-agents`, and each changed render costs one or more provider API calls against the App's or bot's rate limit.
*   One replica renders every origin. A slow provider delays the renders of other origins in the same sweep.
*   A write that keeps failing for now is tried every minute until its delivery ages out.
*   A button press uses the roles of the presser's last sign-in.
*   A superseded run keeps running after its check run is skipped.
*   A `check_run` or `check_suite` trigger never fires for kora's own check runs. A `check_suite` event of a commit with no pull request is not recognised as kora's.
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
*   [Event Spine](2026-11-06-event-spine.md): the run events the event consumer reads.

---

## References

*   [GitHub REST API: check runs](https://docs.github.com/en/rest/checks/runs)
*   [GitHub REST API: reactions](https://docs.github.com/en/rest/reactions/reactions)
*   [Slack reactions.add](https://docs.slack.dev/reference/methods/reactions.add)
*   [Slack chat.postEphemeral](https://docs.slack.dev/reference/methods/chat.postEphemeral)
