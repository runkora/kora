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
*   **Run events:** The run events in `backend/internal/platform/events/catalog.go` include `agents.run.created`, `started`, `resumed`, `idle`, `completed`, `failed`, `budget_exhausted`, `terminated`, `errored`, `guardrail_paused` and `summarized`. `agents.run.errored` records a turn that ended in an error while the run continued. `RunPayload` carries the run id, the agent slug, the state, the start time, the trigger and the delivery that started the run, and carries no summary, no cost and no outcome of a turn. kora-agents stores no outcome of a turn on the run.
*   **Spine consumer:** `kora-triggers` reads the event log through `EventConsumer` (`backend/internal/triggers/consumer.go`). One replica at a time holds the consumer's advisory lock, and the cursor sits in `trigger_event_cursor`.
*   **Deliveries:** `trigger_delivery_runs` records each trigger outcome of a delivery with its `run_id`. The `dispatched` row is written after `StartRun` returns (`backend/internal/triggers/service_ingest.go`). A delivery that a newer fire replaced gets a `superseded` row. A routed delivery that joins a run gets a `joined` row with that run ([Trigger Routing](2026-10-19-trigger-routing.md)).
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

---

## Decision Drivers

*   Every trigger on an integration gives the same feedback with no trigger setup.
*   A new integration adds feedback in its own package, and `kora-triggers` holds no provider field name.
*   No new pod mounts a long-lived provider credential, and the egress gateway gains no proxy path for a platform component.
*   A person who presses a button reaches nothing beyond their own run scope.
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
*   **Option C (rejected):** A delivery that a coalescing window replaced also gets the feedback of the run it folded into. Each run event would follow the fold chain through recursive lookups, and a check run on a replaced commit is not shown.

### Decision 5: How Writes Are Scheduled

*   **Option A (chosen):** Each change of a run's view marks the deliveries that hold the run due, and one writer renders each due delivery with idempotent writes. The writer runs under the existing event consumer's lock, and a failed write is tried again by a sweep one minute later.
*   **Option B (rejected):** A write queue with its own consumer, desired and reported states, and leased claims. It adds state and failure modes that re-rendering with idempotent writes does not need.

### Decision 6: Where the Run View Comes From

*   **Option A (chosen):** The run event payloads. Each run event writes the run's agent, state, start time and the outcome of its last turn on the deliveries that hold the run.
*   **Option B (rejected):** Each render reads the run from a new kora-agents endpoint. kora-agents keeps no outcome of a turn.

### Decision 7: How a New Push Supersedes Older Checks

*   **Option A (chosen):** An origin carries a supersede group, and an origin of a new push marks the older origins of its group superseded. Each superseded origin completes its own open check runs as skipped.
*   **Option B (rejected):** Render supersedes the check runs on the commit in the push's `before` field. It misses the commits before that one when pushes coalesce, and the group mark already covers the `before` commit.
*   **Option C (rejected):** Render reads the other origins of the pull request and judges their check runs. It needs a lookup across origins and per-agent status keys in each origin's state.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A, Decision 6 A, Decision 7 A.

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
	// Author returns the provider's id of the account the writes act as, such as a GitHub App id.
	Author(spec Spec) string
	// Authored reports whether an event is about an item written as author.
	Authored(eventType string, doc any, author string) bool
}

// Origin is the item an event came from.
type Origin struct {
	ID         string            // the delivery's id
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

`Writer` carries the minted token, the API base URL, the integration's namespace and endpoint pins, the product name and the author. `fanOut` matches no trigger for a delivery that `Authored` reports, before any other step. `Render` returns `ErrFeedbackUnavailable` for a failure that can pass and `ErrFeedbackRefused` for any other. `Render` builds the provider's existing address-checked client, `NewEndpointClient` in `backend/internal/platform/clients/github` or `NewClient` in `backend/internal/platform/clients/slack`, from the namespace and pins. The contract package holds no provider code, and `backend/internal/triggers` holds no provider field name.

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
*   A redelivery and a Re-run store their own origin.
*   An origin that replaces its group marks the group's origins of the same integration with a lower `Order` superseded and due. An origin stored after a replacing origin of a higher `Order` is stored superseded. A replay of an old push keeps its old `Order` and supersedes nothing newer.

### 3. Following Runs

The existing `EventConsumer` follows the runs. Its handler updates the run's view before it matches event triggers, and the cursor advances after both.

A run's view is held by the delivery in the event's `RunPayload.DeliveryID` and by the deliveries with a `dispatched` or `joined` row for the run. Each run event writes the view from its payload: the agent, the state and the start time. The view also keeps the outcome of the run's last turn:

*   **`started` and `resumed`:** The outcome is cleared.
*   **`errored`:** The outcome becomes failure.
*   **`guardrail_paused`:** The outcome becomes action_required.

`created`, `idle`, `completed`, `failed`, `budget_exhausted` and `terminated` keep the outcome. A delivery becomes due only when the run's view on it changed.

When `kora-triggers` writes the `dispatched` or `joined` row, a delivery with no view of the run yet takes the view of the delivery that started the run, or a queued view of the trigger's agent. The run's events can reach the consumer before that row exists, and a joined run may record no event after it. The view on the delivery in `RunPayload.DeliveryID` is marked as started.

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

*   **GitHub:** `eyes` for working, `rocket` for waiting and succeeded, and `confused` for failed.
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

*   **`pull_request` and `pull_request_review`:** A check origin on `pull_request.head.sha`. The supersede group is the repository id and the pull request number. A `pull_request` event with action `synchronize` replaces the group. `Order` is `pull_request.updated_at`.
*   **`issues`:** A reaction origin on the issue.
*   **`issue_comment`:** A reaction origin on the comment.
*   **`pull_request_review_comment`:** A reaction origin on the review comment.

Every other event has no origin.

**Check runs:** A check origin gets one check run per agent, and runs of one agent from one origin share that check run.

*   The name is `<product> / <agent>` with the product name from `internal/platform/brand` (e.g., `kora / code-reviewer`).
*   `details_url` is the run page, and `external_id` is `<delivery id>/<run id>` of the working run, or of the latest run when none works.
*   `State` keeps each agent's check run id, and Render updates the check run by that id. A check run with no kept id is looked up among the App's check runs (`app_id`) by its name on the head commit with an external id that starts with the delivery id. Render updates the check run it finds and creates one when none matches. `State` keeps the status, conclusion, title and external id last sent per agent, and Render skips an agent whose check run would not change.
*   Status follows the phase: queued to `queued`, working to `in_progress`, waiting to `completed` with the outcome's conclusion, ended to `completed` with the outcome's conclusion.
*   The conclusions are `success`, `failure`, `action_required` and `cancelled`. `output.summary` carries the run link.
*   While the run works, the check run carries one action: label "Stop run", identifier `stop`.

**Supersede:** A superseded origin completes each of its check runs that it did not last write as completed as `skipped` with the summary "Superseded by a newer commit." It does this once, records it in `State` and then writes nothing.

**Reactions:** When the reaction's state changes, Render removes the reaction it added by the id in `State` and adds the new one. A removal that GitHub answers with 404 counts as success. `State` marks a reaction pending until its create answers. After a create whose answer was lost, the next render lists the item's reactions and removes the others by the App's bot. The reaction it creates names that bot.

**Own checks:** `Author` returns `spec.github.appId`. `Authored` reports a `check_run` or `check_suite` event whose `app.id` is that App.

**Permissions:** `Feedback.Permissions` returns `checks: write` for a check origin, `pull_requests: write` for a review comment and `issues: write` for an issue or an issue comment. An App without `checks: write` still writes reactions. The egress gateway lets `kora-triggers` mint only subsets of these three. The GitHub App needs these permissions. An `Integration` that declares a `spec.github.permissions` ceiling must include them.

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
*   `kora-triggers` mints a `slack_bot` connection. It mints a `github_app` connection only with a non-empty `permissions` map whose keys are drawn from `checks`, `issues` and `pull_requests` and whose values are all `write`.

**Slack connection adapter:** A new adapter type `slack_bot` serves a Slack integration's connection.

*   The Slack definition gains `Credentials`. It projects a `Connection` with adapter `slack_bot`, the Secret key in `slack.botTokenRef` and no base host. It projects no connection when the integration sets no bot token.
*   The connection has no base host. The host conflict rule refuses two connections on one host unless both are `github_app`, and an agent call to `slack.com` would select a connection that refuses every request.
*   `MintStandalone` returns the bot token from the Secret. The response carries no expiry.
*   `Classify` refuses every agent request. An agent reaches Slack only through the Slack MCP server.
*   The ValidatingAdmissionPolicy `kora-integration-children` refuses a `slack_bot` `Connection` without an `Integration` owner. It applies the rule it applies to a `github_app` connection.
*   The tool gateway keeps sending the bot token through the static header path.

**API endpoint:** `kora-triggers` mounts the `kora-integrations` ConfigMap. Each registry entry gains `feedback`, `feedback_author` (the integration's `Author`) and `api_url`. `api_url` is the integration's API base URL after its declared override. `Writer` carries the entry's namespace and `endpoint_pins`. `kora-triggers`, `kora-agents` and identity read `integrations.json` through one reader, `integrations.Registry` in `backend/internal/platform/integrations/registry.go`, each into its own entry type. It re-reads the file when its modification time or size changes, and keeps the last good contents while the file does not parse.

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

A press reaches `kora-triggers` as a `check_run` delivery on the integration's trigger source. The GitHub package reads it: `requested_action` with identifier `stop` is Stop, and `rerequested` is Re-run. The press carries the delivery and the run from the check run's external id `<delivery id>/<run id>` and the presser's account id. Authorization stays in `kora-triggers`. The GitHub App needs a subscription to `check_run` events.

`kora-triggers` handles a press in this order:

1.  It requires that `check_run.app.id` is the integration's App. A `check_run` of another App is not a press and matches triggers as any `check_run` delivery does. It then loads the delivery the external id names and requires that its feedback belongs to the source's tenant and integration. A press on another tenant's or integration's delivery is not a press and records nothing. Every `check_run` or `check_suite` delivery of kora's App matches no trigger (section 5).
2.  It acts on a press at the delivery's first arrival only. A repeated delivery of a press does nothing.
3.  It requires the run to be one of the delivery's runs. A press on another run is refused as `refused_not_found`.
4.  It resolves the presser through identity's resolve endpoint and stores the result on the delivery. A press matches no trigger, and the press path calls the endpoint itself. It requires `sender_match` `link`, and refuses an email match or no match as `refused_unlinked`.
5.  It requires the linked person to be a member of the tenant: a profile, and a live session with a refresh token in the tenant. A person without them is refused as `refused_forbidden`.
6.  It builds claims for the linked user from the subject, the tenant and the user's `roles`. Identity's resolve response gains `roles` from `user_profiles` and the membership result.
7.  It evaluates `agents:runs:<slug>:write` for the run's agent with its policy evaluator. A Re-run fires the trigger as it is now. It also needs that scope for every agent the trigger can start, each candidate of a routed trigger included. When the trigger's sender restriction lists ids, the presser must be one of them. A `check_run` event carries no repository role. The press skips the restriction's roles, and the replay applies the whole restriction to the original event's sender. A denial is refused as `refused_forbidden`.
8.  **Stop:** It refuses a run whose state on the delivery's run view is `completed`, `failed`, `budget_exhausted` or `terminated` as `refused_not_live`. It then reads the run's live state from kora-agents (`RunState` on the agents client) with the token of the trigger that started the run, and refuses an ended or missing run the same way. The view can lag the run. Otherwise it terminates the run through a new `TerminateRun` method on the agents client with the same token. The run's `agents.run.terminated` event completes the check run `cancelled`.
9.  **Re-run:** It replays the run's delivery to the trigger that started the run only. The new delivery records the presser as its sender and the root of the original's redelivery chain as `redelivery_of`. The new run gets its own check run on the same sha. The Re-run fails and starts nothing when the delivery's payload is purged, the delivery arrived on another source or before the source's current signing secret, or the redelivery budget of the chain is spent. A replay is recorded as `rerun_no_run` unless the trigger dispatched or joined a run for it or queued its fire. A trigger that a person turned off, an auto-paused trigger and a match condition that now excludes the event start no run.

A refusal writes nothing to GitHub. Every press on a check run that kora created records `triggers.feedback.action.v1` with the presser as the event's actor. The event carries the integration, the run, the presser's external id and user id, the action and an outcome from `stopped`, `rerun`, `rerun_no_run`, `refused_unlinked`, `refused_forbidden`, `refused_not_found`, `refused_not_live` and `failed`.

### Rationale

None at this time.

---

## Validation

Unit tests cover:

*   The origin of each GitHub and Slack event, its supersede group, and no origin for other events.
*   The phase and outcome of each run state when the last turn failed and when it did not, and the order of runs by start time.
*   The reaction for each mix of run states on GitHub and Slack, including a waiting run whose turn errored.
*   One Slack link per run the delivery started, and none for a joined run.
*   The check run status, conclusion, action and link for each phase.
*   A check run created, kept and updated by its id, and a lost create found among the App's check runs only, with another App's check run of the same name and external id ignored.
*   A `check_run` or `check_suite` event of the integration's App matching no trigger, and one of another App matching as any event.
*   A superseded origin completing its open check runs as skipped once, and writing nothing after.
*   A retry one minute later for an outage, a timeout and an unavailable mint, no retry for a refusal or a refused mint, and the failed write event.
*   The view each run event writes.
*   Stop and Re-run with a linked person with and without the run scope, a linked person with no live session, an unlinked person and a foreign target.
*   A Re-run refused for an agent of the trigger the presser cannot run, and for a presser the trigger's sender restriction excludes.
*   The mint refusal of a caller other than the tool gateway and `kora-triggers`, and of a permission above the ceiling.

`TestPostgres_*` tests cover the view a run event writes on the starting and joined deliveries and due only on a change, the seed of a joined delivery, the supersede of a group's older deliveries, and the write record that keeps a delivery due after a run change during its render.

The local cluster checks use a stand-in provider reached through `spec.endpoints.api`:

*   A pull request delivery creates one check run per agent that moves from `queued` to `completed`.
*   A comment delivery gets `eyes` and then `rocket`.
*   A Slack mention gets `eyes`, `hourglass_flowing_sand` and `white_check_mark`, and one ephemeral message.
*   A stand-in that answers 500 leaves the run unchanged and records `triggers.feedback.write.v1`.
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
*   A person opens the run page for a run summary and cost. The check run carries neither.
*   A comment folded into a newer delivery by a coalescing window shows no reaction.
*   A new push supersedes the older commits' check runs of every agent, including agents the push does not start.
*   A press carries the trigger's token to `kora-agents`. The presser's grants decide whether kora sends the call, and `kora-agents` checks the trigger's grants.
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
*   A button press uses the roles of the presser's last sign-in.
*   On a trigger restricted only by role, a press does not check the presser's GitHub role. The presser's link, membership and kora run scopes still apply. A later change can look up the presser's repository permission.
*   A superseded run keeps running after its check run is skipped.
*   A `check_run` or `check_suite` trigger never fires for kora's own check runs.
*   An admin adds `checks: write` and the `check_run` subscription to the GitHub App. Until then, check run writes fail and record events.
*   Feedback is on for every existing integration once the feature ships.

### Neutral

*   Agents keep replying through their MCP tools.
*   A resumed run updates its completed check run in place back to `in_progress`. Spike item S1 stays open: whether GitHub accepts that update. If GitHub refuses it, the write records a refusal and the check run stays completed until a later change is accepted.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the `Definition` contract this extends, the mint endpoint and the registry file. The Slack connection adapter non-goal is superseded in part.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): the sender resolution the buttons rely on.
*   [Chat Command Triggers](2026-10-20-chat-command-triggers.md): superseded in part.
*   [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md): a replaced delivery gets no feedback.
*   [Trigger Routing](2026-10-19-trigger-routing.md): the `joined` rows a run's view follows.
*   [Event Spine](2026-11-06-event-spine.md): the run events the event consumer reads.

---

## References

*   [GitHub REST API: check runs](https://docs.github.com/en/rest/checks/runs)
*   [GitHub REST API: reactions](https://docs.github.com/en/rest/reactions/reactions)
*   [Slack reactions.add](https://docs.slack.dev/reference/methods/reactions.add)
*   [Slack chat.postEphemeral](https://docs.slack.dev/reference/methods/chat.postEphemeral)
