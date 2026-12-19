# Console settings

**Status:** Accepted
**Date:** 2026-12-17
**PRD:** [Console settings](../prd/console-settings.md)

## Context

The [original dashboard](2026-04-15-policy-administration-dashboard.md) predates resource-owned grants. Most authors now work in agent and integration configuration. Reviewers need tenant-wide tools. The [audit](../architecture/policy-ia-audit-2026-12-16.md) identifies overlapping budget controls and limitations of inspecting other people.

## Options

1. Collapse Policy in place. This keeps administration mixed into daily navigation.
2. Add a new settings route hierarchy and migrate every bookmark and callback. This adds churn and risks breaking integration sign-ins.
3. Give existing pages a shared Settings sidebar selected by route. This preserves bookmarks and keeps one dashboard session.

## Decision

This decision supersedes the Policy navigation in the [policy dashboard ADR](2026-04-15-policy-administration-dashboard.md) and the placement of budget fields in the [cost tracking PRD](../prd/llm-cost-tracking.md).

Use option 3 for the review implementation. Enter through Settings on the console or an existing profile or policy link. Group Profile, access work and diagnostics in the same navigation component on desktop and mobile. Track the last operational location in the dashboard session and default to Runs on a fresh visit. Derive the destination from local dashboard navigation. Do not accept a return URL from a query parameter. Keep the permission provider, guards and service checks. The policy index chooses an authorised destination. Keep resource and event links in their existing context.

Use the existing overview route for bundle health. Retire the assignment percentage and repeated shortcuts. Explain direct-grant inspection and simulation limits. Remove spend controls and values from access authoring and reviews. Use the existing role upsert behaviour that preserves an omitted budget and the dedicated budget update operations in Model Gateway. The role handler currently treats an omitted budget as a request to clear it, even though the repository preserves it. Align the check with the [budget model](2026-06-10-budget-model-redesign.md). An ordinary role upsert without a budget changes scopes only. A supplied change still requires budget write access. Clearing remains a dedicated budget PATCH. This avoids copying a stale limit from the browser over a concurrent edit.

This changes how people inspect and assign access. Agent identity, delegation checks, event production and outbound credential handling remain unchanged.

## Consequences

One console shell preserves current session and drawer behaviour. A hard reload can lose the return target. The URL still says policy when the navigation says Settings. Spend and access authoring are separate tasks. The console loses the ability to set a cap atomically during creation. Do not assume an existing tenant cap or a subsequent edit covers the intervening period. Validate first-use requirements before release. A role writer can now save scope changes on a budgeted role without a separate budget permission. The scope ceiling and the checks on budget changes stay in force.

## Amendment · 18 December · Editing direct access

### Context

The review calls for the same scope selection and review steps when editing a role or a person's grant. The [authorisation model](2026-04-14-policy-gateway-and-authorisation-model.md) treated scopes as immutable. The existing grant PATCH is authorised for budget administrators only.

### Options

- Deleting and recreating a grant changes its ID, loses spend attribution and risks partial failure.
- Extending the budget PATCH would conflate two independent permissions.
- Add a scope-only operation to the existing service, retaining the original grant.

### Decision

Use the third option for the review branch. Amend the immutability rule only for direct human grants. Register PUT on `/api/v1/policy/grants/{id}/scopes` under `platform:grants:write` at both enforcement layers. Reject delegation, check tenant ownership and stored principal type, then enforce the caller's scope ceiling and the same vocabulary rules as creation. Compare the original scopes under a row lock before updating only the scope array. Commit the existing grant update event with the change and kick bundle compilation. An empty replacement requires explicit revocation through Delete.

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

**Context and options.** The browser owns the open panel of a native select. Styling the closed control leaves search and selection feedback inconsistent. A separate picker in each feature duplicates keyboard, focus and layout behaviour. The approved Preferences study established two trigger treatments and a common panel.

**Decision.** Promote the study into a controlled Hades Select. The feature provides value, label, optional grouping and descriptions. Hades owns the anchored panel, filtering, focus and selection. A labelled current value uses the borderless treatment. Standalone fields use soft fill. Reuse those surfaces for specialised choice lists while preserving sentence tokens, action menus, free text suggestions, multi-selects and table pickers. Keep the existing native export for consumers that require browser-native form semantics.

**Consequences.** Tests exercise the visible trigger and options. The application continues to own the allowed choices and every write. This changes presentation only. Agent identity, policy checks and credential handling remain unchanged.
