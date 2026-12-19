# Integration Account Links and Run Attribution

**Status:** Accepted (Amended 2026-12-02)  
**Date:** 2026-12-01  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integrations PRD](../prd/integrations.md). A person links their GitHub or Slack account to their kora account, and a run started by that person's event records them.

---

## Context

A webhook adapter reads who caused an event into `Sender{ID, Roles}` (`backend/internal/triggers/adapter.go`). The GitHub adapter reads `sender.login` and the Slack adapter reads `event.user`. `kora-triggers` checks the value against the trigger's sender restriction in `senderAllowed` (`backend/internal/triggers/service_ingest.go`) and then drops it. `trigger_deliveries` has no sender column. Its only "who" column is `fired_by`, the caller of a manual fire.

`kora-triggers` starts a run with a service token it mints for the source or the trigger. `StartRunRequest` (`backend/internal/platform/clients/agents/client.go`) carries the trigger id, name, kind and delivery id and has no person field. `kora-agents` sets `runs.created_by` from the token subject, and for a webhook trigger that subject is `trigger-source:<source id>`. The run list resolves `created_by_name` through `user_profiles`, and a trigger run resolves to no name.

Inference usage rows record `principal_id`, `run_id` and `delegator_id`. A trigger-started run has no delegation, and its usage names only the agent.

Identity signs people in against the tenant's identity provider and stores one `user_profiles` row per subject and tenant with the provider's `email` claim. It has no table that relates a kora user to an account in an outside system. Its only authorization-code flow is the one where kora is the authorization server for MCP clients, with single-use codes in Redis (`backend/internal/identity/oauth_code_repository.go`). It makes no call to GitHub or Slack.

[Generic Webhook Attribution](2026-11-23-generic-webhook-attribution.md) adds links and an event summary to a run and identifies no person. [Message Sender Header](2026-11-27-message-sender-header.md) tells the agent that a message came from a trigger and names no person behind it.

### Security and Identity

*   A match is a record. `started_by_user_id` appears in no authorization rule, no visibility rule and no budget rule. The run keeps the trigger principal as `created_by`, the agent's own identity and the integration's access.
*   **Principal:** `runPrincipal` (`backend/internal/triggers/service_ingest.go`) picks the principal of the run's token from the trigger and its source, and the sender is not one of its inputs.
*   **Access:** `Authz.checkRun`, `appendScope`, `appendVisibility` and `readsRun` (`backend/internal/agents/run_page.go`) read the agent, `created_by` and the caller's scopes. A matched person does not gain read access to the run.
*   **Budget:** A usage row's `principal_id` and `delegator_id` come from the token of the model call, and the budget counters do not read `runs`.
*   The request field that carries the person is accepted only from a trigger principal. A person or an agent that starts a run cannot set it.
*   A source resolves senders only when an accepted `Integration` projects its `TriggerSource`. The operator takes the proof from the `Integration`. An owner reference or a label on a hand-written `TriggerSource` resolves nobody, and neither does a source created through the API under an integration's name.
*   Identity discards the outside system's access token after it reads the account. No token for a person's outside account is stored, and no agent receives one.
*   Only the signed-in person who started a link can complete it.
*   The sign-in client secret is mounted only in identity. Identity also mounts the Slack bot token for email matching. The tool gateway holds that token to send to the Slack MCP server the integration projects.

### Goals

*   A person links an outside account to their kora user by signing in to the outside system.
*   A Slack integration can match an unlinked sender by verified email when the admin turns that on.
*   A delivery and its run record the outside sender, the matched user and how the match was made.
*   The run list filters by the matched person and usage reports show them.
*   A sender with no match still starts a run.
*   The agent reads who sent each trigger message: the matched person's name, or the outside account's name and provider.

### Non-Goals

*   A run that acts as the matched person.
*   An admin linking an account for another person.
*   Email matching for GitHub.
*   Charging a matched person's budget.
*   A sender restriction on kora users or roles.
*   A prompt in the chat reply that asks a person to link.

---

## Decision Drivers

*   The outside system's stable user id is the only value an event and a sign-in share.
*   Trigger ingest must not wait on an outside system for a linked sender.
*   `created_by` is the token subject in every authorization and visibility rule for runs.
*   Usage rows are written by the inference gateway from the agent's token and carry no trigger context.
*   A link started by one person must not complete for another.

---

## Considered Options

### Decision 1: Where Links Are Stored

*   **Option A (chosen):** A table in identity keyed by tenant, integration and outside user id.
*   **Option B (rejected):** Columns on `user_profiles`. A user can link one account per integration and a tenant can declare several integrations, and the profile upsert at sign-in rewrites the row.
*   **Option C (rejected):** A table in `kora-triggers`. Linking is a sign-in flow for a person, and the profile and the admin member list read links without reading triggers.

### Decision 2: How a Person Proves the Outside Account

*   **Option A (chosen):** An OAuth authorization-code sign-in at the outside system that identity completes. Identity reads the account with the returned token and discards the token.
*   **Option B (rejected):** The person types their username and an admin approves it. An approval step puts an admin in every link.
*   **Option C (rejected):** A code the person posts in Slack or in a GitHub comment. Each integration would need its own verification message and a way to read it.

### Decision 3: Where the Callback Lands

*   **Option A (chosen):** The outside system redirects to a console route. The console calls identity's callback endpoint with the person's session token, and identity completes the link only when the token subject is the user who started it.
*   **Option B (rejected):** The outside system redirects straight to an unauthenticated identity route that trusts the state value. A person who opens a link prepared by someone else would attach their own outside account to the other person's kora user.

### Decision 4: When a Sender Is Resolved

*   **Option A (chosen):** `kora-triggers` resolves the sender at ingest through an internal identity endpoint and stores the result on the delivery.
*   **Option B (rejected):** Reads resolve the sender when a delivery or a run is shown. A later link or unlink would change who an old run says started it.
*   **Option C (rejected):** `kora-triggers` reads the link table in SQL. Email matching calls Slack with a bot token, and that token would then be mounted in `kora-triggers`.

### Decision 5: How Email Matching Gets a Verified Email

*   **Option A (chosen):** Slack only. Identity reads the sender with `users.info` and the integration's bot token and compares the confirmed email with the tenant identity provider's `email` claim.
*   **Option B (rejected):** GitHub as well. GitHub returns a user's verified emails only to that user's own token, and the public profile email is optional and unverified.

### Decision 6: How a Run Records the Person

*   **Option A (chosen):** `StartRunRequest` gains a sender that `kora-agents` accepts only from a trigger principal, and `runs` gains columns for it. `created_by` stays the token subject.
*   **Option B (rejected):** `created_by` becomes the matched user. Run visibility, the "my runs" filter and delegated-run rules read `created_by`, and a match would grant access.
*   **Option C (rejected):** `kora-agents` reads the delivery from the `kora-triggers` tables when it shows a run. Every run read and the run list filter would join a table another service owns.

### Decision 7: How Usage Shows the Person

*   **Option A (chosen):** Usage reads join `runs` on `run_id` at read time.
*   **Option B (rejected):** The inference gateway writes the person on each usage row. The gateway sees the agent's token, and the person would have to travel through the agent's sandbox to reach it.

### Decision 8: What Happens to Links When an Integration Is Removed

*   **Option A (chosen):** Links are removed with the integration. A link row stores the integration's resource UID, and an integration declared again under the same name has no links.
*   **Option B (rejected):** Links survive and attach to the next integration with the same name. A new integration could point at a different organization or workspace, and outside user ids would then resolve to the wrong people.

### Decision 9: Which Slack Sign-In Links an Account

*   **Option A (chosen):** Slack's OAuth v2 flow with the user scope `users:read`. `oauth.v2.access` returns the person's user id under `authed_user` and the workspace under `team`.
*   **Option B (rejected):** Sign in with Slack with the scopes `openid` and `profile`. Slack requires the OpenID scopes in a flow of their own: "Each set of scopes must be requested in separate OAuth flows" (https://docs.slack.dev/authentication/sign-in-with-slack/). Acting as a person later would need a second sign-in beside the link.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A, Decision 6 A, Decision 7 A, Decision 8 A, Decision 9 A.

### 1. Link Table

Identity owns the table, and its migration is generated with `make migrate-create service=identity name=create_integration_account_links`.

```sql
CREATE TABLE integration_account_links (
    tenant_id TEXT NOT NULL,
    integration TEXT NOT NULL,
    integration_uid TEXT NOT NULL,
    provider TEXT NOT NULL,
    external_user_id TEXT NOT NULL,
    external_display_name TEXT DEFAULT '' NOT NULL,
    user_id TEXT NOT NULL,
    method TEXT NOT NULL CHECK (method IN ('link', 'email')),
    created_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT integration_account_links_pkey PRIMARY KEY (tenant_id, integration, external_user_id),
    CONSTRAINT integration_account_links_user_key UNIQUE (tenant_id, integration, user_id)
);
```

*   **`integration`:** The `Integration` resource name. `integration_uid` is its resource UID from the registry file.
*   **`provider`:** The integration's provider, `github` or `slack`. A link event carries it after the integration is removed from the registry.
*   **`external_user_id`:** The outside system's stable id for the account: the numeric GitHub user id as text, or the Slack user id in upper case.
*   **`external_display_name`:** The name the console shows for the account: the GitHub login, or the Slack name. The console never shows a Slack user id.
*   **`user_id`:** The `user_profiles.id` of the kora user in the tenant.
*   **`method`:** `link` for a sign-in and `email` for an email match.

Within one integration, the primary key gives one kora user per outside account and the unique constraint gives one outside account per kora user.

Every read and the resolve endpoint use a row only when its `integration_uid` equals the UID of the integration in the registry file. A row with method `email` is used only while the integration's `email_matching` is true.

### 2. The Accounts Capability

The capability has two parts in `backend/internal/platform/integrations`. `Accounts` is the sign-in a definition declares. It is static, and the operator and identity both read it. `AccountReader` completes a sign-in. An integration package builds one around its typed client, and identity is its only caller.

```go
// Accounts is the account linking an integration supports.
type Accounts interface {
	// OAuth returns the sign-in endpoints and scopes after the declared
	// overrides are applied.
	OAuth(endpoints Endpoints) OAuthConfig
}

// AccountReader completes the sign-in that Accounts describes.
type AccountReader interface {
	// Exchange trades the sign-in code for a token at the outside system.
	Exchange(ctx context.Context, exchange CodeExchange) (OAuthToken, error)
	// Account reads the signed-in account with the token response of the
	// code exchange.
	Account(ctx context.Context, apiURL string, token OAuthToken) (ExternalAccount, error)
}

// EmailMatcher is implemented by an AccountReader whose outside system
// reports a verified email for a sender.
type EmailMatcher interface {
	// VerifiedEmail returns the sender's display name and confirmed email.
	// ok is false, with no email, for a bot, a deactivated account, an account
	// outside the organization and an unconfirmed email.
	VerifiedEmail(ctx context.Context, apiURL, botToken, organization, externalUserID string) (email, displayName string, ok bool, err error)
}

// NameReader is implemented by an AccountReader whose events name a sender by
// id only, so the console can show a name for a sender no one has linked.
type NameReader interface {
	// DisplayName returns the sender's name, "" for an account the outside
	// system does not know. organization is the outside account the
	// integration connects.
	DisplayName(ctx context.Context, apiURL, botToken, organization, externalUserID string) (string, error)
}

// MemberChecker is implemented by an AccountReader whose sign-in does not
// report the outside account the person signed in to. Identity stores a link
// only for a member of the integration's outside account.
type MemberChecker interface {
	IsMember(ctx context.Context, apiURL, botToken, organization, externalUserID string) (bool, error)
}

// ObjectKeyReader is implemented by an AccountReader whose events name an
// outside object by id where its run source label shows a key.
type ObjectKeyReader interface {
	ObjectKey(ctx context.Context, apiURL, botToken, organization, object string) (string, error)
}

type OAuthConfig struct {
	AuthorizeURL string
	TokenURL     string
	APIURL       string
	Scopes       []string
	// ScopeParam is the authorize query parameter that carries Scopes, or
	// "" for scope.
	ScopeParam string
	// OrganizationParam is the authorize query parameter that names the
	// outside account to sign in to, or "" when the outside system has none.
	OrganizationParam string
	// ExtraParams are fixed authorize query parameters the provider requires
	// (Atlassian: audience, prompt; Notion: owner). A key the sign-in sets
	// itself (client_id, redirect_uri, state, response_type, the scope
	// parameter, the organization parameter, the PKCE parameters) is refused when the definition registers: `Register` panics.
	ExtraParams map[string]string
}

type CodeExchange struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	Code         string
	RedirectURI  string
}

// OAuthToken is the token response of a code exchange. It is never stored.
type OAuthToken struct {
	AccessToken string
	// UserID and Organization are the account the token response names,
	// when the outside system reports it there.
	UserID       string
	Organization string
}

type ExternalAccount struct {
	// ID is the stable user id. DisplayName is what the console shows.
	ID          string
	DisplayName string
	// Organization is the outside account the user signed in to, when the
	// outside system reports one.
	Organization string
}
```

*   **GitHub:** The sign-in client is the GitHub App's client id and client secret. The web flow needs no scope. `Account` calls `GET /user` and returns the numeric `id` and the `login`.
*   **Slack:** The sign-in is Slack's OAuth v2 flow. The authorize URL carries the user scope `users:read` in `user_scope` and no bot scope, and `OrganizationParam` is `team`. `Exchange` calls `oauth.v2.access` and returns the user token with `authed_user.id` and `team.id`. `Account` calls `users.info` for that user with the user token and returns the user id, the display name (else the real name, else the handle) and the team id. Slack implements `EmailMatcher` and `NameReader` with `users.info` and the bot token.
*   **Plane:** [Plane Integration](2026-12-02-plane-integration.md) defines the sign-in. Plane implements `NameReader` and `MemberChecker` with the workspace members API and the workspace API token. Before it stores a link, identity calls `IsMember` and answers `wrong_organization` for a person outside the workspace.

`users:read` is the scope `users.info` requires (https://docs.slack.dev/reference/methods/users.info). It reads member profiles without their email. Acting as the person will add user scopes to the same authorize URL. Slack adds the requested scopes to the ones the person already granted (https://docs.slack.dev/authentication/installing-with-oauth/), and the link flow and the link row do not change.

The outside API calls live in typed clients: `backend/internal/platform/clients/github` gains the code exchange and `GET /user`, and a new `backend/internal/platform/clients/slack` holds the Slack calls. A failed code exchange records its status and leaves the response body out of the span and the log. Identity builds each client for the integration's namespace with `httpclient.NewForDeclaredEndpoint`. The client follows a redirect only to the same host and checks the address of each connection as [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md), section 9, requires.

### 3. How Identity Learns the Sign-In Client

Identity mounts the `kora-integrations` ConfigMap that [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) defines. Each entry's `account_linking` block gives the client id, the authorize, token and API URLs, the `email_matching` flag and the outside account the integration connects.

The operator copies the sign-in client secret and the Slack bot token into the Secret `kora-integration-secrets` in the system namespace, under the keys `<namespace>.<name>.client-secret` and `<namespace>.<name>.bot-token`. Only identity mounts it. `RegistryConfig` in `backend/internal/identity/config.go` gains `integrationsPath` and `integrationSecretsPath`. Identity reads the registry again when the file changes and reads a secret from the mount at each use.

The redirect URI is the console's callback route, `/api/integration-links/callback` on the console's public URL. The chart renders it into identity's config as `integrationLinks.callbackURL`. It takes the console's public URL from `frontend.config.nextPublicAppUrl`, and from `https://<frontendHost>` when that value is empty. The chart value `identity.config.integrationLinksCallbackURL` replaces the whole URL. The chart refuses a value that is not an absolute `http` or `https` URL. An admin registers that URL in the GitHub App and the Slack app. The Slack app lists `users:read` under its user token scopes.

### 4. Link Flow

```
 person      console (BFF)           identity               Redis        outside system
   │ Link account │                      │                    │                │
   ├─────────────►│ POST .../start       │                    │                │
   │              ├─────────────────────►│ store state        │                │
   │              │                      ├───────────────────►│                │
   │              │◄─ authorize_url ─────┤                    │                │
   │◄─ redirect ──┤                      │                    │                │
   ├── sign in and approve ───────────────────────────────────────────────────►│
   │◄─ redirect to the console callback with code and state ───────────────────┤
   ├─────────────►│ POST .../callback    │                    │                │
   │              ├─────────────────────►│ take state         │                │
   │              │                      ├───────────────────►│                │
   │              │                      │ exchange code      │                │
   │              │                      ├────────────────────────────────────►│
   │              │                      │ read the account   │                │
   │              │                      ├────────────────────────────────────►│
   │              │                      │ store link, publish event           │
   │              │◄─ link ──────────────┤ discard the token  │                │
   │◄─ profile ───┤                      │                    │                │
```

1.  **Start:** Identity checks that the integration exists in the caller's tenant and supports linking. It stores the state under `kora:integration-link:state:<state>` with a 10 minute expiry. The value holds the tenant, the user id, the integration name and UID, and the return path. An empty `return_to` becomes `/profile`. Identity refuses a `return_to` that is not a relative path. It also refuses one whose path holds `//`, a `.` or `..` segment, a backslash or an encoded slash, backslash or dot. The state is 32 random bytes in URL-safe base64 from `randomToken` (`backend/internal/identity/oauth_service.go`), stored and taken as `oauth_code_repository.go` stores a code.
2.  **Sign-in:** The authorize URL carries `response_type=code`, the client id, the callback URL, the scopes in the definition's scope parameter and the state. A Slack authorize URL also carries `team` with the integration's team id. Identity refuses an authorize URL whose scheme is not `http` or `https`.
3.  **Callback:** Identity takes the state with `GETDEL`. It refuses the call when the state is missing, when its user or tenant differs from the token's, or when the integration's UID has changed.
4.  **Exchange:** Identity exchanges the code with the client secret and calls `AccountReader.Account`. It refuses an account whose `Organization` differs from the integration's outside account. For Slack that value is the team id. It refuses a token response that holds a token identity signed, and never sends that token on.
5.  **Store:** An outside account that another user holds with method `link` is refused with 409. In one transaction identity removes the user's existing row in that integration and any `email` row for the outside account, inserts the `link` row and publishes the events. A person who links a second account replaces their first. A person who signs in to the account they already hold keeps the row, and no event is published.
6.  **Discard:** The outside access token is not stored or logged.

### 5. Routes

All routes are under identity's base path `/api/v1/identity`. The self-service routes run on the scope-gated chain with an empty required scope, and the handler acts only on the token subject. That chain rejects personal access tokens, and the handlers refuse a caller whose principal type is not `HUMAN` (see the `POST /oauth/code` handler).

*   **`GET /integration-links`:** The caller's link state for each integration in the tenant that supports linking.

    ```json
    {
      "links": [
        {
          "integration": "github-example-org",
          "provider": "github",
          "display_name": "example-org",
          "state": "linked",
          "external_display_name": "dev-operator",
          "linked_at": "2026-11-29T10:12:00Z"
        },
        { "integration": "slack-engineering", "provider": "slack", "display_name": "Engineering", "state": "none" }
      ]
    }
    ```

    `state` is `linked`, `email` or `none`.

*   **`POST /integration-links/{integration}/start`:** The console sends `{"return_to": "/settings/connected-accounts"}`. The older `/profile` return still forwards the link result to Connected accounts. The response is `{"authorize_url": "https://github.com/login/oauth/authorize?..."}`. It returns 404 for an unknown integration and 409 with code `linking_not_supported` for one with no `accountLinking`.
*   **`POST /integration-links/callback`:** The request is `{"code": "...", "state": "..."}`. The response is the link in the shape above with `return_to`. It returns 400 with code `invalid_state`, 403 when the state belongs to another user, 409 with code `account_already_linked`, 409 with code `wrong_organization` for an account of another workspace, 502 with code `sign_in_failed` when the outside system refuses the exchange, and 503 with code `linking_unavailable` when the client secret is not mounted. A state completes one callback, and a refused callback uses it up.
*   **`DELETE /integration-links/{integration}`:** Removes the caller's `link` row and returns 204. It returns 404 when the caller has none.
*   **`GET /integrations/{integration}/members`:** Every tenant member with their link state for one integration, for the People table. It needs `identity:users:read`. It takes `search`, `state` (`linked` or `not_linked`), `page` and `limit` as `GET /users` does. `page` is at most 1000000 and `search` at most 200 characters, and a larger value returns 400. A member matched by email counts as linked while email matching is on. `total` is the number of members that match `search` and `state`. `linked` is the number of tenant members with an account in the integration. `external_display_name` and `linked_at` are present when `method` is not null. An unknown integration returns 404 with code `resource_not_found`.

    ```json
    {
      "members": [
        {
          "id": "usr_42b7e9c1",
          "email": "dana.lee@example.org",
          "display_name": "Dana Lee",
          "external_display_name": "dana-lee",
          "method": "link",
          "linked_at": "2026-11-24T08:00:00Z"
        },
        { "id": "usr_7d1c03aa", "email": "kim.wells@example.org", "display_name": "Kim Wells", "method": null }
      ],
      "total": 12,
      "linked": 8,
      "page": 1,
      "limit": 20
    }
    ```

*   **`GET /integration-link-counts`:** The counts for the Integrations list, readable with `identity:users:read`. The response is `{"members": 12, "linked": {"github-example-org": 8, "slack-engineering": 10}}`.
*   **`POST /internal/integration-links/resolve`:** The request is `{"tenant_id": "example", "integration": "github-example-org", "external_user_id": "583231"}`. The response is `{"user_id": "usr_42b7e9c1", "display_name": "Dana Lee", "method": "link"}`, or `{"method": "none"}` for a sender with no match and for an unknown integration. It returns 502 or 503 when email matching cannot read the sender from the outside system. The response carries `external_name`, the outside account's name: the name stored with a link or match, or the name `users.info` returns for an unmatched Slack sender. A failed name lookup leaves it out, and the sender still resolves. The chain is `AuthMiddleware` and `mw.RequireSystemCaller(logger, "kora-triggers")`.
*   **`POST /internal/integration-links/object-key`:** The request is `{"tenant_id": "example", "integration": "plane-example", "object": "<project id>"}`, and the response is `{"key": "FAC"}`. The key is `""` for an integration whose reader reads no keys or that has no bot token in identity. It returns 400 for an object that is not a UUID, and 502 with the code `object_key_lookup_failed` when the outside system does not answer. Identity keeps a key for an hour. The chain is the one of the resolve route. [Plane Integration](2026-12-02-plane-integration.md) uses it for the work item key on a run source link.
*   **`POST /internal/integration-links/sweep`:** The request is `{"tenant_id": "example", "integrations": [{"name": "github-example-org", "uid": "5f0b1d2e-..."}]}`. Identity deletes the tenant's rows whose name and UID are not in the list and returns `{"removed": 1}`. It returns 400 for a request with no `integrations` list, and an empty list removes every row of the tenant. `mw.RequireSystemCaller(logger, "operator")` limits the route to the operator.

The edge already refuses the `/api/v1/identity/internal/` prefix. `identityRoutes()` in `backend/cmd/identity/main.go` gains the prefixes `/api/v1/identity/integration-links` with an empty scope, and `/api/v1/identity/integrations/` and `/api/v1/identity/integration-link-counts` with `identity:users:read`, and the typed identity client gains `ResolveIntegrationSender`, `ResolveObjectKey` and `SweepIntegrationLinks`.

### 6. Email Matching

Email matching runs inside the resolve endpoint, after the link lookup finds nothing, for an integration whose definition implements `EmailMatcher` and whose `email_matching` is true:

1.  Identity calls `VerifiedEmail` with the integration's bot token. The Slack app needs the `users:read` and `users:read.email` scopes.
2.  The sender matches when Slack reports `is_email_confirmed`, the account is not a bot and not deactivated, and its `team_id` is the integration's.
3.  Identity looks for `user_profiles` rows in the tenant whose `email` equals the Slack email without regard to case. Exactly one row is a match. A user who already holds a row in that integration for another Slack account is not matched.
4.  Identity stores the match as a row with method `email` and the Slack name, and publishes the event. Later events from that sender resolve from the row without a call to Slack.

The trust basis has two sides. Slack states that it has confirmed the address for the account. kora's side is the `email` claim of the tenant's identity provider, the same value that identity stores at sign-in. Identity does not read `email_verified` from the tenant identity provider today, and the tenant's provider is trusted for its own users' emails.

A person who links replaces their `email` row. A person appears as matched by email on their profile after the first event they send.

### 7. Sender on a Delivery

`Sender` gains `ExternalID` and `Name`. The GitHub adapter fills them from `sender.id` and `sender.login`. The Slack adapter fills `ExternalID` from `event.user` and leaves `Name` empty. `kora-triggers` records the resolve response's `external_name` as the name when the event carries none. The sender restriction keeps reading `Sender.ID` and does not change. GitHub's `ghost` placeholder account gets no `ExternalID`, and its deliveries record no sender.

A source row records the integration that owns it. The operator sends the name of the `Integration` that projects a `TriggerSource` as `Item.Integration` (`backend/internal/platform/declarative/contract.go`), and `webhook_sources` stores it:

```sql
ALTER TABLE webhook_sources ADD COLUMN integration TEXT;
```

The column is null for a source created through the API and for a `TriggerSource` that no `Integration` projects. `owningIntegration` (`backend/internal/operator/declared.go`) sets the name only when all of these hold:

*   The source's controller owner reference is an `Integration` of the namespace, and that `Integration` exists with the reference's UID and is not being deleted.
*   The `Integration` has a true `Accepted` condition and a valid spec.
*   The `Integration`'s `status.children.triggerSource` is the source's name.
*   The source's spec equals the `TriggerSource` spec the `Integration` projects now, including the provider and the signing secret reference.

The owner reference and the `runkora.io/integration` label on the source are not proof. An `Integration` change reconciles the `TriggerSource` resources of its namespace, and the next apply of a source that no longer passes the check clears its column. A source that the operator cannot apply, such as one whose signing Secret is missing, keeps its stored row until it applies again. Write access to `Integration` resources, to their status and to the Secrets they reference is the boundary of this check.

`kora-triggers` records and resolves a sender only for a source with an integration:

1.  **Ingest:** The delivery row stores `sender_external_id` and `sender_name` when the event carries an outside user id of at most 255 characters.
2.  **Resolve:** When at least one trigger of the source matches the delivery, `kora-triggers` calls the resolve endpoint once with the source's integration and the outside user id, and stores `sender_user_id` and `sender_match`. A delivery that no trigger matches is not resolved, and its `sender_match` stays null.
3.  **Bound:** The token fetch and the call share a 2 second timeout (`senderResolveTimeout` in `backend/internal/triggers/sender.go`) and run before the delivery is acknowledged. A call that fails or times out leaves `sender_match` null on the delivery. The run starts with match `none`, and the delivery proceeds. A repeat or a replay of that delivery calls the resolve endpoint again.
4.  **Signal:** A failed call logs a warning with the source, the integration and the delivery, and adds to the counter `kora.triggers.sender_resolutions` with `result="failed"`. The counter's other results are `link`, `email` and `none`.
5.  **Repeats:** A duplicate delivery and a replayed delivery copy the sender of the original delivery and make no resolve call when the original carries a match.
6.  **Coalescing:** A run that starts from several coalesced deliveries records the sender of the newest one. A delivery that joins a running run sends its own sender with its message, and the run keeps the sender it started with.

A trigger's prompt template can read `meta.sender.name`, `meta.sender.user_name` and `meta.sender.match`. `user_name` is the matched person's display name in `user_profiles`. The three fields are empty for a delivery with no sender. The template has no field for the outside user id, the matched user id or an email. A match condition cannot read the three fields. Identity fills a display name from the email, then the subject, for a person with no name. The template and the message header show an email name and leave a subject name out.

`trigger_deliveries` gains four columns:

```sql
ALTER TABLE trigger_deliveries
    ADD COLUMN sender_external_id TEXT,
    ADD COLUMN sender_name TEXT,
    ADD COLUMN sender_user_id TEXT,
    ADD COLUMN sender_match TEXT CHECK (sender_match IN ('link', 'email', 'none'));
```

All four are null for a delivery with no sender, such as a scheduled fire. A `Delivery` in `GET /api/v1/trigger-deliveries` gains:

```json
"sender": {
  "external_id": "583231",
  "name": "dana-lee",
  "user_id": "usr_42b7e9c1",
  "user_name": "Dana Lee",
  "match": "link"
}
```

`user_name` is the display name in `user_profiles` for the delivery's tenant, read at query time. `match` is absent for a delivery that was not resolved.

The delivery list takes `sender_user=<user id|me>` and keeps the deliveries whose sender was matched to that person. The filter does not combine with `trigger_id` or `agent_type_id`, and the index `idx_trigger_deliveries_tenant_sender_user` on `(tenant_id, sender_user_id, received_at DESC, id DESC)` serves it.

### 8. Sender on a Run

`StartRunRequest` gains one field on the client and on the server:

```go
// Sender is who caused the delivery that starts the run. kora-agents
// accepts it only from a trigger principal.
Sender *RunSender `json:"sender,omitempty"`

type RunSender struct {
	ExternalID string `json:"external_id"`
	Name       string `json:"name,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	// Match is link, email or none.
	Match string `json:"match"`
	// Provider is the provider of the source's integration, github or slack.
	Provider string `json:"provider,omitempty"`
}
```

`kora-agents` checks the field in `authorizeTriggerAttribution` (`backend/internal/agents/run_attribution.go`) after the trigger claim passes. A request with a `sender` and no accepted `trigger_id` is refused with `ErrTriggerAttributionRefused` and returns 403.

`SendRunMessageRequest` on the client and `SendMessageRequest` on the server gain the same `sender` field for a delivery that joins a running run. `kora-agents` accepts it only with an accepted `trigger_id` and checks it as it checks a start. The `trigger_message` event of the run records it. The run's sender columns keep the sender of the delivery that started the run. The token of a joined message stays the trigger principal's, and the sender adds no grant and no budget.

`checkedSender` refuses a malformed sender with `ErrRunSenderInvalid` and 400. `external_id` is required, `match` is `link`, `email` or `none`, `user_id` is set exactly when `match` is `link` or `email`, and each string holds at most 255 characters. `kora-triggers` keeps to the same limits before it sends a sender.

The `runs` table records the sender in new columns and an index for the filter:

```sql
ALTER TABLE runs
    ADD COLUMN started_by_user_id TEXT,
    ADD COLUMN sender_external_id TEXT,
    ADD COLUMN sender_name TEXT,
    ADD COLUMN sender_match TEXT CHECK (sender_match IN ('link', 'email', 'none')),
    ADD COLUMN sender_provider TEXT;

CREATE INDEX idx_runs_tenant_started_by_user ON runs (tenant_id, started_by_user_id, created_at DESC);
```

A run's `started_by` object gains the same `sender` object a delivery carries. The `actor` of a `RunEventSummary` gains an optional `external_id`, the same outside user id, for the GitHub and Slack adapters. A reader compares it with `sender.external_id` to tell that a later event came from the run's sender. Every run read returns it, and `user_name` is read from `user_profiles` for the run's tenant at query time.

`GET /api/v1/runs` and `GET /api/v1/runs/stream` gain the filter `started_by_user`, a user id or `me`. `me` is the token subject. The filter narrows the runs the caller can already see. `appendScope`, `appendVisibility` and `readsOwnRuns` do not read the new column. The `q` search of both routes also matches `sender_name` and the matched person's display name.

The header line of a trigger message ([Message Sender Header](2026-11-27-message-sender-header.md)) adds the delivery's sender after the delivery id:

```
[kora: from trigger pr-review (id 3f9c2a71), delivery 7b21e0d4, sent by Dana Lee (linked account)]
[kora: from trigger slack-mentions (id 51ad9e02), delivery 0e4f6c13, sent by Slack account dana (not linked to a person)]
```

*   A matched sender appears as the person's display name and the match method.
*   An unmatched sender and a matched person with no display name appear as the provider and the outside account's name.
*   A sender with no match and no name adds nothing to the line.
*   The line carries no outside user id and no kora user id. A display name identity filled from the email shows as that email.
*   The session manager cleans each sender field as it cleans the other header fields.

The first message reads the sender that the run recorded. A joined message reads the sender of its request, and `kora-agents` reads the person's display name from `user_profiles` for the run's tenant.

### 9. Usage

The inference gateway adds one read, `GET /v1/analytics/started-by`, under `platform:analytics:read`. It takes the `days` parameter of `GET /v1/analytics/principals` and groups the usage of trigger-started runs by the person who started them. It returns the 100 people with the highest cost:

```json
{
  "people": [
    {
      "user_id": "usr_42b7e9c1",
      "display_name": "Dana Lee",
      "run_count": 14,
      "request_count": 212,
      "total_tokens": 1840233,
      "estimated_cost_usd": 12.41
    }
  ]
}
```

The query joins `inference_usage.run_id` to `runs.id` in the caller's tenant and reads `runs.started_by_user_id`, `agent_types.identity_mode` and `user_profiles.display_name`. [Database Migrations](2026-09-10-database-migrations.md), Decision 3, permits these query-time reads across services. The response holds totals per person and no run id. It leaves out the runs of a delegated agent, the runs with no matched person and a `started_by_user_id` with no `user_profiles` row in the tenant. `display_name` is the person's profile name, empty when identity filled it with the subject. `inference_usage` gains no column. Budget checks and `GetRunPrincipal` do not change.

### 10. Removal

The operator calls the sweep endpoint for every served tenant each time it renders the registry file: on a change to an `Integration`, on its deletion, on each sync period and at start. A failed call is logged and the next render sends the list again. The list holds every `Integration` in the tenant's namespace that is not being deleted, including one the registry file leaves out. A deleted integration's rows are removed, and so are the rows of an integration that was deleted and declared again under the same name with a new UID. Deliveries and runs keep the sender values they recorded.

### 11. Events

*   **`identity.integration_link.created.v1`:** A link row was stored, with the subject `integration-links/<integration>/<external_user_id>`. The payload holds the integration, the provider, the outside user id and display name, the user id and the method. The event's principal is the person for a sign-in and the `kora-triggers` caller for a row that the resolve endpoint stores.
*   **`identity.integration_link.removed.v1`:** A link row was removed. The payload adds `reason`: `unlinked`, `replaced` or `integration_removed`.
*   **`agents.run.*`:** `RunPayload` is the payload of every run event, and it gains `started_by_user_id`, `sender_external_id` and `sender_match`.
*   **`agents.run.message_received.v1`:** The three fields keep the run's starter. The payload gains `message_sender_external_id`, `message_sender_user_id`, `message_sender_match` and `message_sender_provider` for the sender of the delivery that sent the message. They are empty for a message with no sender.
*   **`triggers.delivery.failed.v1` and `triggers.delivery.denied.v1`:** `DeliveryPayload` gains the same three fields.

Each event is published in the transaction of its write with `events.Publish`. The new types are registered in `backend/internal/platform/events/catalog.go`.

### Rationale

The outside user id joins a sign-in to an event without a call to the outside system at ingest. Recording the result on the delivery and the run fixes who started a run at the time it started. Leaving `created_by` alone keeps every existing access rule out of reach of a match.

---

## Implementation

The work ships in the stacked chain that [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) lists:

1.  The link table, the `Accounts` capability, the typed clients, the link flow, the self-service and member routes, the resolve and sweep endpoints, Slack email matching and the link events.
2.  The `Sender` fields, the delivery columns, the resolve call at ingest, the `StartRunRequest` field, the `runs` columns, the run list filter, the usage read and the run and delivery event fields.
3.  The profile page's linked accounts and the People table.

---

## Validation

The local cluster checks use a stand-in provider reached through `spec.endpoints`:

*   A person completes the link flow and `GET /integration-links` reports `linked` with the stand-in's display name.
*   A callback with another person's state returns 403 and stores nothing.
*   A second person who signs in with an outside account that is already linked gets 409.
*   A webhook from the linked account starts a run whose delivery and run record the user and `link`.
*   A webhook from an unknown account starts a run that records the outside id and `none`.
*   The first message of a run started by the linked account names the person in its header, and a message that an unknown account joins names the outside account.
*   A Slack event from an unlinked account with a confirmed matching email records `email`, and the same event records `none` with `emailMatching` off.
*   A person with a match on a run they cannot read still gets 404 for that run.
*   A caller that is not a trigger principal cannot set `sender` on `POST /api/v1/runs`.
*   `GET /api/v1/runs?started_by_user=me` returns the caller's trigger-started runs, and `GET /v1/analytics/started-by` returns their usage.
*   Deleting the `Integration` removes its links, and declaring it again reports no links.

---

## Consequences

### Positive

*   A run started from a pull request comment or a Slack mention shows the kora user behind it.
*   The profile, the People table and trigger ingest read one table.
*   Old runs keep the person they recorded when a link changes.

### Negative

*   Identity gains outbound calls to GitHub and Slack and holds a Slack bot token.
*   Attribution trusts `kora-triggers`. A caller with a trigger principal's token can state any sender.
*   A run started during a resolve failure stays unmatched. Only a repeat or a replay of its delivery is resolved again.
*   An email match stays in use after the person's email changes in either system, until they link, the setting is turned off or the integration is removed.
*   A matched person cannot open a run they started through a trigger unless their own scopes allow it.
*   Events sent before a person links stay unmatched.
*   Every person links again after an integration is removed and declared again.
*   The first Slack event from each unlinked sender adds a call to Slack to ingest while email matching is on.
*   A delivery that a trigger matches waits up to 2 seconds on identity before it is acknowledged.
*   A delivery that no trigger matches records the outside id and no match.
*   `kora-agents` does not check that a sender's `user_id` is a member of the tenant.
*   A replayed delivery keeps the match of its original after the link changes.
*   The usage read in the inference gateway reads tables that `kora-agents` and identity own.
*   The agent reads an unmatched sender's outside account name, and the sender chooses that name.

### Neutral

*   The sender restriction and budgets do not change.
*   A delivery from a source with no integration records no sender.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the `Integration` resource, the registry file and the definition package this decision extends.
*   [User Profiles Table for Principal Attribution](2026-04-19-user-profiles-table-for-principal-attribution.md): the table a link's `user_id` and the email comparison read.
*   [OAuth2 Web-Redirect Clients](2026-07-28-oauth2-web-redirect-clients.md): the operator-rendered file that identity mounts and reloads, the pattern the integration registry follows.
*   [OIDC Client Secret Projection for Confidential Tenants](2026-03-31-oidc-client-secret-projection-for-confidential-tenants.md): the aggregated Secret pattern the sign-in client secret uses.
*   [Agent Triggers and Webhook Ingestion](2026-06-17-agent-triggers-and-webhook-ingestion.md) and [Chat Command Triggers](2026-10-20-chat-command-triggers.md): the sender the adapters read.
*   [Generic Webhook Attribution](2026-11-23-generic-webhook-attribution.md): display attribution on a run, beside which the person is added.
*   [Message Sender Header](2026-11-27-message-sender-header.md): the header an agent reads and the trigger line that section 8 extends with the sender.
*   [Runs List Live Stream](2026-11-25-runs-list-live-stream.md): the run list filters this decision adds to.
*   [Event Spine](2026-11-06-event-spine.md): the event types and the publish path.
*   [Database Migrations](2026-09-10-database-migrations.md): cross-service reads at query time.
