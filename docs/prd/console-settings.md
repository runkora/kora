# Console settings

**Status:** Implemented
**Created:** 2026-12-17
**Last Updated:** 2026-12-20
**Owner:** Console
**Stakeholders:** Agent builders, tenant administrators, auditors and inference administrators

## Executive summary

Give settings their own navigation. People configure agents in context and visit Settings when they need to review personal information, administer access or diagnose policy. Spend management belongs in Model Gateway.

## Problem statement

Agent builders need to manage access while configuring a resource. Administrators need to inspect access across the tenant. Mixing both tasks in the main navigation makes it harder to find the right controls. Asking for a spending limit during an access change also assumes that the same person manages both.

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

Members and administrators must be able to follow bookmarks and return to a filtered view on desktop and mobile. An access edit must preserve existing limits. Tenants that require a spending cap from the first request must provision access and the cap together through the API or declared configuration.

## Access and spending limits

Deleting a role or grant removes any limit attached to that record. The confirmation must identify the affected assignment and explain the loss of the limit without exposing spending details.

## Access administration

An access administrator can search for a person and confirm the selected recipient before granting access. Editing a role or a direct human grant opens its creation wizard at scope selection. The administrator reviews the changes before saving. The subject stays fixed, and a change to a grant preserves its identifier, spend attribution and inference limits. A stale grant edit must fail without restoring revoked access. Resource-owned grants remain managed at the source.

A reviewer can inspect all scopes from a single row in the roles, grants and My access tables. On a phone, a member can link accounts, inspect permissions and check key expiry on the API keys page without sideways scrolling. A budget editor can read the explanation, amount and cadence together in one form.

## Personal API keys

Members can create, review, change permissions on and revoke their own keys from Settings → Personal → API keys. Profile no longer lists or loads keys. The creation flow starts with no permissions selected and reveals the secret once. A member following setup guidance can return to the same console location. Existing key bookmarks still work. Inference history remains available for each key in Model Gateway.

## Personal settings

A member can check which identity and organisation they are using, switch among eligible organisations, change console defaults, connect an external identity, inspect permissions and manage personal API keys. Give each task its own Personal entry. Keep sign-in details read-only. An account link explains how events are attributed. A role or direct grant explains access. An account link alone grants no platform scopes.

Show permissions in everyday language and offer the underlying scopes grouped by source. Distinguish narrower grants, absent scopes and unavailable data. Use only the person's own access. Keep specific decisions in the resource and administrative diagnostics. Retain deep links, including sign-ins already underway.

Members and administrators must be able to distinguish an empty result from a failed permission lookup and retry a failed save. Resetting layouts must preserve favourites. The preferred landing page must never override a deep link or open an unavailable destination.

## Shared select controls

A person changing a preference, filtering runs or completing a wizard should recognise the same choice and selection behaviour throughout the console. A labelled row with a current value can use a borderless trigger. A field in a form, a standalone filter or a stacked phone layout needs a soft fill. A menu must distinguish the current choice from the option being explored, support keyboard dismissal without a write, and keep long lists searchable. Preserve the available options, groups, permissions and stored values, including empty values that clear filters.

## Permissions

People composing direct grants, role mappings and personal API keys should recognise the same permission categories, actions, search, review and live explanations of required access. Keep broad access separate from selecting individual resources. Show what will be added or removed before saving. If the saved selection changed during editing, keep the newer state and ask the editor to reload. Preserve budgets and the existing ownership rules.

For an individual agent, Manage runs includes Read runs, and Read runs includes View agent. Show and lock required permissions as soon as someone makes a selection. When they clear it, keep permissions they selected independently. Apply the same hierarchy to existing assignments and show the full access before saving.

Choosing an MCP tool or a set of tools includes access to the MCP gateway. Show that requirement once, even for several tools. A bulk selection of individual tools or models must leave permissions covering future resources untouched.

A member investigating a refusal can open My access at the relevant permission. Use the same categories in read-only mode. Identify the source of access and distinguish a partial match from unavailable data. Administrators can choose a principal, an action and a resource, inspect known grants, and try a separate simulation. Unknown role membership must remain visible. A reviewer with event access can open relevant history from a role, grant, key or access check.

Keep spending controls in Model Gateway. Explain that personal keys spend against their owner's limits.

### Role descriptions and grant summaries

Administrators can record who a role is for and when to assign it. The description is optional. It can change independently of the role name and permissions. A direct grant identifies its recipient and has no description.

Use the API key builder’s groups and action labels for both roles and direct grants. Keep cards and rows compact. The scope count opens a searchable breakdown with exact scope names. Align the heading, search field and group rows on phones and larger screens.
