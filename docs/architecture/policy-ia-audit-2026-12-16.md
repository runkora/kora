# Policy in the console

16 December 2026 · Revised 17 December 2026 · Current-state IA audit at `ad58812b` · Discussion draft

**Test removing Policy from the main sidebar entirely.** Put cross-resource access reviews and changes in tenant administration. Keep day-to-day controls beside the resource, audit history in Events and spend management in Inference. The working assumption is that deliberate visits to policy administration are infrequent, even though policy affects every run.

This review follows console code, policy handlers, [the dashboard decision](../adr/2026-04-15-policy-administration-dashboard.md) and selected issue reports. It covers what the UI offers. We have no production navigation data, observed sessions or interviews in this review. Frequency and preferred starting points remain hypotheses.

## Who sees the clutter?

The [sidebar](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/_utils/nav-entries.ts) lists up to seven Control Plane destinations, six Policy destinations and nine Model Gateway destinations. Policy sits between the other two. Its share can reach six of 22 for a fully privileged user. The [sidebar component](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/_components/dashboard-sidebar.tsx) drops empty groups.

| Read access | Policy links | Consequence |
| --- | --- | --- |
| Neither grants nor roles | None | Sidebar consolidation has no benefit here. Test discoverability in Profile and at the point of denial. |
| Roles only | Roles | The current /policy redirect to Overview leads to a grants guard. An administration link must open Roles for this user. |
| Grants only | All except Roles | Overview still offers Roles links. Evaluate loads role options separately and falls back to an empty list on failure. |
| Both | All six | A reference lookup, a diagnostic and a routine admin change get equal prominence. Read access alone confers no editing rights. |

## What each destination does

| Today | Useful question | Finding and candidate placement |
| --- | --- | --- |
| [Overview](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/overview-tab.tsx) | Has policy been published? What changed recently? | Counts, recent grants, role summaries, bundle status and shortcuts. Scope Coverage measures the share of vocabulary assigned at least once. More assignments need not improve safety. Keep publication status in diagnostics and use Events for history. |
| [Grants](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/grants-tab.tsx) | Who has an explicit assignment? How do I give one person access? | Central write surface for human grants and a cross-resource inventory. Keep direct grants distinct from role access. Preserve links to owners. |
| [Roles](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/roles-tab.tsx) | What should members of an identity-provider role receive? | Maps role names to scopes and budgets. Membership lives with the identity provider. Reserved and locked Git-managed roles have no edit controls. Keep scope mapping beside direct grants. Move budget controls to Inference. |
| [Vocabulary](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/vocabulary-tab.tsx) | What scopes exist and where are they assigned? | Read-only reference. Scope selection also happens inside authoring flows. Test the label “Scope reference” under advanced tools. |
| [Routes](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/routes-tab.tsx) | Which scope protects this platform endpoint? | Service registrations help platform engineers debug routing. Keep beside scope reference. These registrations alone cannot explain third-party API failures. |
| [Evaluate](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/evaluate-tab.tsx) | What assignments can I see? Would this scope check pass? | Starts with the caller. Other lookups require a principal type and ID. A separate simulation accepts a scope and optional role. Keep “Check access” easy to reach and distinguish inspection from hypothetical checks. |

## Where users already encounter policy

| Task | Current path | Where context gets lost |
| --- | --- | --- |
| Understand my permissions | [Profile](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/profile/_components/profile-page.tsx) breaks down roles and grants, falling back to session scopes. | A [disabled action](../../frontend/src/components/permission-hint.tsx) can explain which operation is unavailable without telling me who can change it. |
| Configure an agent | Choose identity mode, then [Tools & access](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/agents/_components/builder/step-tools.tsx). Configuration also shows [Effective access](../../frontend/src/components/effective-access-panel.tsx). Agent Overview lists [Grant Scopes](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/agents/%5Bslug%5D/_components/agent-overview-cards.tsx). | The preview explains hosts, connections and environments. A delegated action also depends on the [starter's live permissions](../concepts/platform-tokens.md). Neither the preview nor the agent's grant list settles that question. |
| Change a machine assignment | [Grant owner links](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_utils/grant-owner.ts) lead to the agent, triggers, integration or API keys. | Some links land on a list. Some identifiers have no link. Opening the owner can require separate permission. Keep ownership visible even when the viewer cannot edit. |
| Control spend | [Model Gateway Budgets](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/model-gateway/budgets/_components/budgets-shell.tsx) includes tenant, grant and role controls. | The same assignments surface in two places. Use this as the sole place to view and change spend limits. Test whether users can find a person or team without knowing how the limit is stored. |
| Investigate a change or denial | [Events](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/events/_types/index.ts) groups grant and role changes under Policy and tenant caps under Budgets. [Inference logs](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/model-gateway/_components/logs-tab.tsx) filter policy denials. | A change event and a decision on a particular request answer different questions. Evaluate takes fresh inputs and does not replay a run. |

## Two ways a review can give false confidence

1. **A search miss can mean “on another page”.** [Grants loads 50 rows](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/grants/page.tsx) per request. Card and table filters operate on the loaded rows. Test with the only matching principal on page two before choosing this as the default review surface.
2. **An empty lookup can mean “unknown”.** The [explain handler](../../backend/internal/policygw/handlers_explain.go) lacks another person's OIDC roles. Evaluate explains this above the form, then says “this principal has no permissions” for an empty result. A person with role-only access is the counterexample. The [simulator](../../backend/internal/policygw/service.go) can assume a role. That cannot establish membership or reconstruct the delegation and policy state at the time of a run.

## Evidence from runs

The following automated reports document symptoms. They do not establish root cause, how a person investigated, or demand for a particular screen.

- [#1120](https://github.com/runkora/kora/issues/1120) reports a rejected CI rerun with a named repository scope. Can the operator find the owning agent and check whether that action was intended?
- [#1050](https://github.com/runkora/kora/issues/1050) reports an issue search denied despite apparently matching configuration. Can the operator compare what was requested with what was assigned and recognise when to escalate?
- [#1094](https://github.com/runkora/kora/issues/1094) reports GitHub refusing a reaction during otherwise completed runs. Can the operator identify the upstream response before considering a broader platform grant?

Use all three in a walkthrough. A design that always directs the operator to create a grant would mislead them. [#443](https://github.com/runkora/kora/issues/443) also records the reasoning behind moving machine grant management to the owners.

## Revised IA experiment

Remove all six Policy links from primary navigation. Test **Tenant administration → Access** from the tenant menu as a secondary destination for authorised users. Make it discoverable for single-tenant admins too. Keep existing URLs and open the first permitted section. A person reviewing their own permissions still starts in Profile.

| Question | Starting point | What belongs there |
| --- | --- | --- |
| What can this agent use? | Agent configuration | Tools, connections, environments, model selection and the effect of identity mode |
| Why did this action fail? | Run or inference log | The attempted action, relevant identity and known reason. Link to the owner when permitted. |
| Who has access across this tenant? | Tenant administration → Access | Direct grants, role mappings and access checks. Keep scope and route references and bundle status available as diagnostics. |
| Who changed access and when? | Events | Filtered change history. Link to it from administration without creating a second audit log. |
| What can this team spend? | Inference → Budgets, currently Model Gateway → Budgets | Spend, limits, reset periods and pooling. Organise around the tenant, team or person and show where a limit comes from. |

### Separate spending from permission to act

A team may be allowed to use a model and still have exhausted its monthly budget. The first question concerns entitlement. The second concerns consumption. Keep model entitlements visible in an access review. Send a budget denial to Inference when authorised, with no suggestion to widen permissions.

- Remove the budget step and summaries from the [grant wizard](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/create-grant-wizard.tsx) and [role wizard](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_components/create-role-wizard.tsx), along with budget columns, details and role edit controls in Access.
- Keep policy storage and enforcement. [Budget edits](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/policy/_services/policy-server.ts) already have separate PATCH operations. [Role updates](../../backend/internal/policyservice/roles/repository.go) preserve the stored budget when omitted. Respect independent read and write permissions and Git ownership.
- Before separating the workflows, test onboarding when a limit must apply from first use, and revoking a grant or deleting a role that carries a limit. Make downstream consequences clear without embedding a second budget editor. Check that Inference can reach every assignment. The [current page](https://github.com/runkora/kora/blob/ad58812bdca8bb9f9bb992617641cd9ab85c2024/frontend/src/app/%28dashboard%29/model-gateway/budgets/page.tsx) requests only the first 500 grants.

Keep identity verification, delegation, credential handling and authorisation unchanged. A saved change can take time to [reach enforcement points](policy-plane.md).

### What to test

Ask a tenant admin to onboard a team, an auditor to trace a revoked permission, a builder to investigate a failed run and a spend owner to change a team's cap. Start with their last real example. Compare first click, completion, handoffs and unnecessary access changes. Include a roles-only reader, a single-tenant administrator and a Git-managed tenant. Check whether people can distinguish insufficient permissions from exhausted spend. If admin discovery suffers, test the tenant menu label and placement before restoring a primary entry.

No navigation, permissions or product behaviour changed in this audit.
