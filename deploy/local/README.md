# Local Tenant Resources

Local-only tenant resources applied after the platform installation. Platform setup, image redeployment, and Helmfile environment values are documented in [docs/contributing/local-development.md](../../docs/contributing/local-development.md).

## Directory Structure

```
deploy/local/
├── connections/   # Connection resources for the example tenant (Kubernetes)
├── declarative/   # One of each declarative resource kind for the example tenant
├── fixtures/      # Example tenant workload
├── integrations/  # Integration resources for the example tenant (GitHub)
├── marketplace/   # SkillMarketplace for the example tenant
├── observability/ # LGTM stack the platform exports telemetry to
└── tenants/       # KoraTenant resources
```

## Tenant Registry

The operator derives `kora-tenants` in `kora-system` from `KoraTenant` resources.

## Adding or Updating a Tenant

Add or edit an `KoraTenant` resource in `tenants/`, then apply it. `make cluster-deploy` applies every file in `tenants/` with the Dex host for `KORA_LOCAL_DOMAIN`:

```bash
make cluster-deploy
```

## Connections and Integrations

`make cluster-deploy` applies each resource only when its prerequisite credential is available:

| Resource | Credential |
|---|---|
| `integrations/github.yaml` | GitHub App private key at `secrets/kora-github-app.pem`. The `Integration` projects the `github-clear-route` trigger source, connection and MCP server. |
| `connections/kubernetes.yaml` | A `Secret` named `kora-local-token` in `kora-tenant-example`, holding a bearer token for the target cluster. `scripts/cluster/register-k8s-connection.sh` creates it, along with the ServiceAccount and the connection itself. |

A resource without its credential is skipped, not failed.

## Declarative Resources

`declarative/` holds one example of each declarative kind for the example tenant, applied by hand as described in [declarative/README.md](declarative/README.md).

## Fixtures

`fixtures/kora-tenant-example.yaml` is the example tenant's workload: a self-contained `Deployment` and `Service` for local testing.

## Skill Marketplaces

`marketplace/team-skills.yaml` registers `anthropics/skills` as a skill marketplace for the example tenant. It reads the repository with the GitHub App key at `secrets/kora-github-app.pem`. Without that file, it reports `CredentialUnavailable`. See [Register a skill marketplace](../../docs/guides/register-skill-marketplace.md).
