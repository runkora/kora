# Console settings

**Status:** Implemented
**Created:** 2026-12-17
**Last Updated:** 2026-12-19
**Owner:** Console
**Stakeholders:** Agent builders, tenant administrators, auditors and inference administrators

## Executive summary

Give settings their own navigation. People configure agents in context and visit Settings when they need to review personal information, administer access or diagnose policy. Spend management belongs in Model Gateway.

## Problem statement

The [IA audit](../architecture/policy-ia-audit-2026-12-16.md) found that administrators see six policy links alongside everyday work. A person granting access encounters budget setup even when someone else controls spend. We have evidence of confusing denials but no visit-frequency data. Treat infrequent admin work as a hypothesis.

## Goals and objectives

- Keep operational navigation focused and make it easy to return to work.
- Separate personal information, access administration and technical diagnostics.
- Keep existing links working and preserve independent read and write permissions.
- Leave enforcement, credentials, identity, resource ownership and spend resolution unchanged. No new member directory, entitlement model, billing page or historical replay.

## User stories and acceptance criteria

- As a member, I can open Settings on desktop and mobile, find my profile, linked accounts and permissions, and return to my previous page. I see no empty admin sections.
- As an access reviewer, I can inspect direct grants, roles and scope checks where authorised. I know when a result excludes role access. A roles-only reader can open Roles directly.
- As a platform operator, I can reach bundle status, scope reference and routes from Settings. A bookmark opens the same tool.
- As a spend owner, I manage limits in Model Gateway. Changes to role scopes leave existing limits intact. A new access assignment has no newly specified spend limit.

## Proposed solution

Use a single Settings entry and replace the console navigation while inside Settings. Keep identity and tenant switching on Profile. Give Preferences, Connected accounts and My access their own pages. Give personal API keys a separate page alongside Profile. Group access work separately from read-only diagnostic tools. Keep resource-specific configuration with the resource and change history in Events.

## Validation and rollout

Compare first clicks, wrong turns and completion in a tenant with separate access and spend admins. Test a member, a roles-only reader, a grants reader and a full admin, including a narrow screen. Verify bookmarked URLs and returning to a filtered view. Require no budget fields in access edits and no loss of existing limits. Check onboarding with a required first-use cap before rollout. Tenants relying on a combined write must keep using the existing API or declared configuration until that workflow is resolved.

## Risks and open questions

Discoverability may suffer if Settings is hidden in a menu. Check first use without prompting. Revocation still removes any limit attached to the deleted record. Review how to communicate that consequence without exposing spending details. Existing policy and budget APIs remain available. Reverting the console changes restores previous navigation without data migration.

## Review round two · 18 December

An access administrator can search for a person in the same paged table used for decision models. Editing a role or a direct human grant opens its creation wizard at scope selection. The administrator reviews the changes before saving. The subject stays fixed, and a change to a grant preserves its identifier, spend attribution and inference limits. A stale grant edit must fail without restoring revoked access. Resource-owned grants remain managed at the source.

A reviewer can inspect all scopes from a single row in the roles, grants and My access tables. On a phone, a member can link accounts, inspect permissions and check key expiry on the API keys page without sideways scrolling. A budget editor can read the explanation, amount and cadence together in one form.

### Personal API keys

Members can create, review, change permissions on and revoke their own keys from Settings → Personal → API keys. Profile no longer lists or loads keys. The creation flow starts with no permissions selected and reveals the secret once. A member following setup guidance can return to the same console location. Existing key bookmarks still work. Inference history remains available for each key in Model Gateway.

### Personal settings review · 19 December

A member can check which identity and organisation they are using, switch among eligible organisations, change console defaults, connect an external identity, inspect permissions and manage personal API keys. Give each task its own Personal entry. Keep sign-in details read-only. An account link explains how events are attributed. A role or direct grant explains access. An account link alone grants no platform scopes.

Show permissions in everyday language and offer the underlying scopes grouped by source. Distinguish narrower grants, absent scopes and unavailable data. Use only the person's own access. Keep specific decisions in the resource and administrative diagnostics. Retain deep links, including sign-ins already underway. Defer sessions, notifications and organisation administration.

Test on desktop and phone with a member and administrator, multiple organisations, empty data, a permission lookup failure and a failed save. Resetting layouts must preserve favourites. The preferred landing page must never override a deep link or open an unavailable destination.

### Shared selects · 19 December 2026

A person changing a preference, filtering runs or completing a wizard should recognise the same choice and selection behaviour throughout the console. A labelled row with a current value can use a borderless trigger. A field in a form, a standalone filter or a stacked phone layout needs a soft fill. A menu must distinguish the current choice from the option being explored, support keyboard dismissal without a write, and keep long lists searchable. Preserve the available options, groups, permissions and stored values, including empty values that clear filters.
