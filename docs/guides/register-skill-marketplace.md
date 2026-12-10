# Register a skill marketplace

In runkora, a tenant's users browse and read agent skills on the Skills page. The skills come from GitHub repositories that platform teams register as skill marketplaces. A marketplace can be the organisation's own repository of skills, or a third-party one such as `anthropics/skills`.

Each marketplace reads its repository with its own GitHub App. This allows a tenant to register repositories from several GitHub organisations.

The following guide assumes kora is already installed and the tenant exists. See [Tenants](tenants.md) to create one.

## Creating the GitHub App

Create a GitHub App in the organisation that owns the repository, and give it the **Contents: Read-only** repository permission. Install it on the repository, then generate a private key. You will need the App ID from the App's settings page, the installation ID from the installation URL, and the private key.

kora mints every token for the marketplace's repository alone, even when the App is installed across the whole organisation. Public repositories can also be read with an App that is not installed on them.

## Registering a skill marketplace

A skill marketplace is registered with the `SkillMarketplace` CR in the tenant's namespace. Store the App's private key in a Secret in the same namespace:

```bash
kubectl create secret generic skills-github-app \
  --namespace kora-tenant-example \
  --from-file=private-key.pem=./app-private-key.pem
```

Then register the marketplace:

```yaml
apiVersion: runkora.io/v1alpha1
kind: SkillMarketplace
metadata:
  name: team-skills
  namespace: kora-tenant-example
spec:
  origin: internal
  github:
    owner: example-org
    repo: skills
    ref: main
    app:
      appID: "4015347"
      installationID: 139299720
      privateKeySecretRef:
        name: skills-github-app
        key: private-key.pem
```

- `metadata.name`: the marketplace's slug in kora. The name `bundles` is reserved, and a marketplace with that name is not served.
- `origin`: whether the skills are your organisation's own (`internal`) or a third party's (`external`). The Skills page shows this as a badge on every skill.
- `github.owner` and `github.repo`: the repository holding the skills. A namespace can register a repository once.
- `github.ref`: the branch to track, or a commit SHA to pin. kora tracks the default branch when this is left out.
- `github.app`: the App ID, the installation ID, and the Secret key holding the App's private key. The Secret must be in the same namespace as the marketplace.

Every folder with a `SKILL.md` is listed as a skill when its frontmatter has a `name` and a `description`. A skill kept under more than one skills root, such as `.agents/skills/pdf` and `.claude/skills/pdf`, is listed once, from the first folder in path order.

A `SkillMarketplace` is declarative, applied the way you manage the rest of your cluster. Commit it to your GitOps repository, or `kubectl apply` it for a quick start. To list what is registered:

```bash
kubectl get skillmarketplaces -A
```

The `Phase` column reports `Pending`, `Aggregated`, or `Invalid`. When the key is missing or cannot be used, the marketplace still reports `Aggregated` with the reason `CredentialUnavailable`. Its skills will not load until the key is fixed.

Users need the `skills:read` scope to open the Skills page. Every built-in role from `kora-viewer` up holds it, so no role change is needed. Only a user who holds `kora-finops` alone needs a tenant role with the scope. See [managing roles](policy-and-roles.md#managing-roles).

## Bundle skills

A skill bundle groups skills from any of the tenant's marketplaces under one slug. Declare one as a `SkillBundle` resource (see [Declarative resources](declarative-resources.md#bundle-skills)), or manage it through the API:

| Request | Scope | Does |
| --- | --- | --- |
| `GET /v1/bundles` | `skills:read` | Lists the tenant's bundles |
| `GET /v1/bundles/{slug}` | `skills:read` | Reads one bundle |
| `POST /v1/bundles` | `skills:bundles:write` | Creates a bundle from `slug`, `name`, `description` and `skills` |
| `PATCH /v1/bundles/{slug}` | `skills:bundles:write` | Changes `name`, `description` or the whole `skills` list |
| `DELETE /v1/bundles/{slug}` | `skills:bundles:write` | Deletes a bundle |

```bash
curl -X POST https://api.example.com/v1/bundles \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"slug": "code-review", "name": "Code review",
       "skills": [{"marketplace": "team-skills", "path": "skills/pdf"}]}'
```

The slug is a lowercase DNS label. Each skill names a marketplace of the tenant and the skill's folder. A write that names another marketplace returns `400`. A skill the marketplace does not serve is kept and left out of every read of the bundle. Each skill in a read carries its title, description, repository, ref and the commit it is served at. When a marketplace cannot be read, its skills carry no catalog fields and the response lists the marketplace under `failures`.

`kora-builder` and the roles above it hold `skills:bundles:write`. A bundle declared as a resource returns `409` with the code `managed_by_resource` on a change or delete. Each write records a `skills.bundle.created.v1`, `skills.bundle.updated.v1` or `skills.bundle.deleted.v1` event.

A bundle holds up to 50 skills.

### Skills in runs

Assign bundles to an agent (see [Create an agent](create-an-agent.md)). Every run of the agent starts with the skills of its bundles at the commit each marketplace serves when the run starts. A skill held by two bundles is delivered once. Claude Code, Codex and OpenCode list the skills from the first turn. The sandbox sees them read-only at the same path, so a skill's scripts run there like any command.

A skill whose marketplace or files cannot be read when the run starts is not delivered, and the run starts with the rest. When skills-service cannot answer, the run starts with the last skills its agent received on that agent pod, if the pod still holds their files, and with no skills otherwise. A skill whose name is not a plain folder name, with a file outside its folder, or whose name an earlier skill already holds, is not delivered. A run starts with up to `skills.runSkillBytes` of skill files, 8 MiB by default and no cap at `0`. Set it in the chart under `skillsService.configOverrides` with the module `cmd/skills-service` (see [Service configuration](install-on-kubernetes.md#service-configuration)). Files are counted in bundle order and then skill order, and a skill that would pass the cap is not delivered. One skills-service replica resolves up to `skillsService.runResolutions` run starts at once, 2 by default, and the rest wait their turn. A file committed as executable (mode `100755`) is written executable, so a script runs as `./scripts/check.sh`. `GET /api/v1/runs/{id}` returns `skills`: each bundle with its skills, and each skill with its commit, or an `error` for one not delivered: `marketplace_unavailable`, `skill_unavailable`, `too_large`, `invalid_name`, `invalid_path` or `duplicate_name`. When skills-service could not answer, `skills` carries `"error": "skills_unavailable"` and lists the bundles with no skills. Each skill the run started with from its agent's last skills is listed with its commit and `"stale": true`.

## Limits

Platform teams can cap how much of each repository kora reads with `skillsService.limits` in the chart. Skills and files over a limit are skipped and logged. Setting a limit to `0` removes it.

| Limit | Default | Caps |
| --- | --- | --- |
| `skillsPerMarketplace` | 500 | Skills listed per marketplace |
| `filesPerSkill` | 500 | Files listed per skill |
| `bytesPerFile` | 128 KiB | The size of one file |
| `skillMdBytesPerMarketplace` | 8 MiB | Every `SKILL.md` in a marketplace together |
| `bytesPerTenant` | 512 MiB | Skill files of every marketplace of one tenant together. A new commit past it is not read, and the commit served before it stays served |
| `archiveBytes` | 256 MiB | Skill files read from one commit's tarball. Files past it are read one by one |
| `fallbackReads` | 500 | Files read one by one after a tarball past `archiveBytes`. A commit with more is not read, and the commit served before it stays served |

kora checks each marketplace's branch for a new commit every 10 minutes. On a new commit it reads only the files the tenant does not already hold, and caches every file of every skill. A request is served the cached commit while a check runs. When no check has succeeded for an hour past the interval, a request waits for the check. A file that several commits or marketplaces of one tenant hold is cached once for that tenant. The interval is `marketplace.checkIntervalSecs` (600), set under `skillsService.configOverrides` with the module `cmd/skills-service`.

## Reference

See [Agent Skills](../adr/2026-08-17-agent-skills.md) for how kora reads and caches marketplaces.
