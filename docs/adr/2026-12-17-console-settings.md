# Console settings

**Status:** Accepted
**Date:** 2026-12-17
**PRD:** [Console settings](../prd/console-settings.md)

## Context

The [original dashboard](2026-04-15-policy-administration-dashboard.md) predates resource-owned grants. Authors manage access for individual agents and integrations on those resources. Administrators need a tenant-wide view of roles and direct grants. The people who manage access and the people who set inference budgets can have different permissions.

## Options

1. Collapse Policy in place. This keeps administration mixed into daily navigation.
2. Add a new settings route hierarchy and migrate every bookmark and callback. This adds churn and risks breaking integration sign-ins.
3. Give existing pages a shared Settings sidebar selected by route. This preserves bookmarks and keeps one dashboard session.

## Decision

This decision supersedes the Policy navigation in the [policy dashboard ADR](2026-04-15-policy-administration-dashboard.md) and the placement of budget fields in the [cost tracking PRD](../prd/llm-cost-tracking.md).

Use a shared Settings sidebar selected by route. Enter through Settings on the console or an existing profile or policy link. Group Profile, access work and diagnostics in the same navigation component on desktop and mobile. Track the last operational location in the dashboard session and default to Runs on a fresh visit. Derive the destination from local dashboard navigation. Do not accept a return URL from a query parameter. Keep the permission provider, guards and service checks. The policy index chooses an authorised destination. Keep resource and event links in their existing context.

Use the existing overview route for bundle health. Explain the limits of direct-grant inspection and simulation. Keep spend controls in Model Gateway. Under the [budget model](2026-06-10-budget-model-redesign.md), a role update that omits the budget preserves its current limit. Supplying a budget change requires budget write access. Clearing a limit uses the dedicated budget PATCH. This prevents a scope edit from overwriting a concurrent budget change.

This changes how people inspect and assign access. Agent identity, delegation checks, event production and outbound credential handling remain unchanged.

## Consequences

One console shell preserves current session and drawer behaviour. A hard reload can lose the return target. The URL still says policy when the navigation says Settings. Spend and access authoring are separate tasks. The console loses the ability to set a cap atomically during creation. Do not assume an existing tenant cap or a subsequent edit covers the intervening period. Validate first-use requirements before release. A role writer can now save scope changes on a budgeted role without a separate budget permission. The scope ceiling and the checks on budget changes stay in force.

## Amendment · 18 December · Editing direct access

### Context

Administrators need to change a person's permissions without losing the grant ID, spend attribution or budget. The [authorisation model](2026-04-14-policy-gateway-and-authorisation-model.md) treated scopes as immutable. The existing grant PATCH is authorised for budget administrators only.

### Options

- Deleting and recreating a grant changes its ID, loses spend attribution and risks partial failure.
- Extending the budget PATCH would conflate two independent permissions.
- Add a scope-only operation to the existing service, retaining the original grant.

### Decision

Allow scope changes through a dedicated operation on direct human grants. Register PUT on `/api/v1/policy/grants/{id}/scopes` under `platform:grants:write` at both enforcement layers. Reject delegation, check tenant ownership and stored principal type, then enforce the caller's scope ceiling and the same vocabulary rules as creation. Compare the original scopes under a row lock before updating only the scope array. Commit the existing grant update event with the change and kick bundle compilation. An empty replacement requires explicit revocation through Delete.

### Consequences

This changes what a person can access. Identity, delegation markers, grants owned by other resources, credential handling and budget writes stay unchanged. A concurrent scope edit requires reopening the grant. A concurrent budget change survives. Deploy the policy service before enabling the edit action in the console.

## Amendment · 19 December · Personal API keys

### Context

A personal token represents its creator across platform APIs. Its inventory on Profile and creation in Model Gateway split a single task and suggest that the key only works for inference.

### Options

We considered keeping the two entry points, putting all key actions on Profile, and giving keys their own page in personal settings.

### Decision

Use one API keys page under Personal in Settings. Redirect the former gateway route and link to the page from setup and usage. Keep inference request counts and dates with inference logs. They cannot establish when a key last accessed another API.

### Consequences

This changes how members manage what a key can access. Identity still owns the token lifecycle and policy limits permissions to the caller's access. Agent identity and credential brokering stay unchanged. Profile no longer depends on the token list. Key management no longer depends on inference telemetry.

## Personal navigation and preferences · 19 December 2026

The combined profile mixes identity, event attribution and permission review. In place of a longer profile or duplicated panels, route each task separately within the existing dashboard layout. Keep Profile at its original address. Send new integration sign-ins to Connected accounts and forward the two recognised result fields from old Profile returns. Reuse the existing tenant switch and never derive identity or membership from preferences.

My access uses the caller's policy explanation and the descriptions from their effective scopes. Derive labels and matching sources using the console's scope hierarchy. A scope that covers only a child resource must never appear to cover the whole category. When explanation fails, show available session scopes with a warning. Do not infer denied actions from missing data. Resource checks continue to decide what the agent or person can access. No new evaluation endpoint or change to credential handling is involved.

Extend the existing [preferences document](2026-05-08-user-app-preferences.md) for default destination, time display and table density. The dashboard root resolves a permitted console destination from navigation entries, never a user-provided redirect URL. Keep theme local to the browser. Apply time preferences to activity timestamps and page size to supported lists. Preserve explicit resource links, fixed picker sizes, expiry dates and the timestamps in raw event payloads. A failed save is visible and retryable. Existing sessions and previously saved documents keep working.

### Shared select controls · 19 December 2026

**Context and options.** The browser owns the open panel of a native select. Styling the closed control leaves search and selection feedback inconsistent. A separate picker in each feature duplicates keyboard, focus and layout behaviour.

**Decision.** Use a controlled Hades Select with a shared panel and two trigger styles. The feature provides value, label, optional grouping and descriptions. Hades owns the anchored panel, filtering, focus and selection. A labelled current value uses the borderless treatment. Standalone fields use soft fill. Reuse those surfaces for specialised choice lists while preserving sentence tokens, action menus, free text suggestions, multi-selects and table pickers. Keep the existing native export for consumers that require browser-native form semantics.

**Consequences.** Tests exercise the visible trigger and options. The application continues to own the allowed choices and every write. This changes presentation only. Agent identity, policy checks and credential handling remain unchanged.

## Unified permission review · 20 December 2026

### Context and options

The key builder shows required access while the grant and role wizards show only selected scopes. Separate pickers can disagree about the same scope. Replacing policy with client-side checks would also lose the context of a real request. Reuse the key builder's presentation and keep the existing authorities for each workflow.

### Decision

Share permission grouping, selection, review and dependency explanations in the console. Each caller supplies its permitted vocabulary and its own save operation. Preserve explicit choices separately from policy expansion.

My access uses the caller's explanation in read-only mode. Use existing lookup and simulation APIs in Check access. Label incomplete evidence and assumed roles. A simulated result cannot establish membership or replay a past decision.

Link to Events for history and to My access from access denials. Keep links subject to the viewer's permissions.

Use conditional writes for role and personal key edits, following the existing direct grant conflict handling. Check the original selection or revision at the write boundary. Distinguish role creation from editing to avoid overwriting an existing mapping or recreating a removed one. Preserve the existing API contracts for other clients. Reject a stale console write and show how to reload. Keep the key grant replacement and cleanup under Identity.

### Consequences

This changes how users inspect and edit what a principal can access. Identity, authorisation and outbound credential handling retain their existing responsibilities. The UI still cannot guarantee a first-use spending cap across separate writes. Keep atomic onboarding in the existing combined API or declared configuration where a cap is mandatory.

## Amendment · Role descriptions and grant summaries

### Context

A role with hundreds of scopes can fill a card with a handful of long identifiers. An administrator may also need to explain when to assign it.

### Decision

Keep the optional description on the role mapping. Authors supply it in the console or on a declared PolicyRole. A missing description on an API update preserves the existing value. An explicit empty string clears it. Include the original description in the console’s conditional edit alongside the original ID and scopes. Role descriptions are display metadata. They confer no access and have no effect on the policy bundle.

Use the API key builder’s permission groups, action labels and counts to summarise assigned scopes. Inspect exact scopes on demand. Keep grants focused on the recipient and permissions.

The console reads roles and grants in batches so search covers every page. Larger tenants can take longer to load.

### Consequences

Descriptions can become outdated. Administrators can inspect the assigned permissions to check what a role or grant allows. Identity, credential handling and budget ownership stay unchanged.
