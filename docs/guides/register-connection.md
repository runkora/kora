# Register a connection

For agents to be effective, they often need to reach external services. runkora grants this access through a `Connection`, which brokers the agent's request. The egress gateway intercepts the agent's outbound call and injects the credential in flight, provisioning for the upstream service just-in-time. The agent never holds the secret and cannot exfiltrate it.

Connections are namespaced. Apply one in a tenant namespace for that tenant to use.

The following guide assumes kora is already installed. See [Deploying runkora](deployment.md) for the install.

## Configuring a connection

A connection is defined using the `Connection` CRD. The operator folds it into the egress-gateway config. Agents can then be granted access to the connection within the tenant.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Connection
metadata:
  name: prod-cluster
  namespace: kora-tenant-example
spec:
  adapter: kubernetes
  baseHost: k8s.example.com
  secretRef: prod-cluster-token
  secretKey: token
  caCert: |
    -----BEGIN CERTIFICATE-----
    ...
    -----END CERTIFICATE-----
```

- `adapter`: selects the credential mechanism. See [Adapters](#adapters) for the available adapters and their config.
- `baseHost`: the upstream host the gateway terminates and re-originates, such as `k8s.example.com`.
- `secretRef`: the name of a Secret in the same namespace holding the credential material. `secretKey` is used to target a key within the Secret when there is more than one key.
- `config`: adapter-specific settings that are passed to the adapter as written. Key names follow each adapter's own convention, for example `placeholderEnv` for `apikey`. Each adapter's keys are listed under [Adapters](#adapters).

A `Connection` is declarative, applied the way you manage the rest of your cluster. Commit it to your GitOps repository, or `kubectl apply` it for a quick start. To list what a tenant has:

```bash
kubectl get connections -n kora-tenant-example
```

## Adapters

The `adapter` selects how the gateway obtains the upstream credential. kora provides a default `passthrough` for all whitelisted egress that does not require token injection. The available adapters:

### github_app

Authenticates an agent to GitHub as a GitHub App installation. A `github_app` connection comes from a GitHub `Integration`, which holds the App's ID, installation, owner and permission ceiling. See [Connect GitHub, Slack, Plane, GitLab and Atlassian](integrations.md). A `Connection` with this adapter that you declare yourself is refused.

The connection has the integration's name. It does not name repositories. An agent is narrowed to specific repositories when a connector is attached to it, which compiles to a qualified grant; the App installation bounds everything beyond that.

A tenant can hold one GitHub integration, and so one `github_app` connection, per GitHub organization, each with its own `owner`. A request whose path names an owner, such as a clone or `/repos/{owner}/...`, uses the connection with that `owner`. A GraphQL request uses the connection of the owners its document names, or of the objects its node ids identify. A search request uses the connection of its `repo:`, `org:` or `user:` qualifiers. A request tied to no owner, such as a `viewer` query, uses the one connection the agent is granted. An agent granted several of them is denied that request with the reason `connection_unresolved`, and the denial states which part could not be tied to an owner. The operator rejects a second `github_app` connection on the same host that repeats an `owner`, and a connection of another adapter on a host an existing connection already serves.

### kubernetes

Authenticates an agent to a Kubernetes API server as a ServiceAccount. `secretRef` should hold the bearer token under `secretKey: token`. The adapter reads no `config`.

Set `caCert` to the cluster's CA certificate in PEM. It is a connection field rather than adapter config, because the gateway makes the outbound TLS connection and no adapter dials the upstream.

Extract it from your kubeconfig:

```bash
kubectl config view --raw --minify \
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d
```

`baseHost` must be a DNS hostname, not a bare IP. TLS to an IP literal carries no SNI, and the sandbox's egress interception cannot authorize it.

### apikey

Injects a static secret, such as a personal access token or an API key, into the request headers of one host. Use it for a host that none of the other adapters fits, for example the GitHub Packages npm registry.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Connection
metadata:
  name: github-packages
  namespace: kora-tenant-example
spec:
  adapter: apikey
  baseHost: npm.pkg.github.com
  secretRef: github-packages-token
  config:
    headers:
      - name: Authorization
        prefix: "Bearer "
    placeholderEnv: NPM_TOKEN
```

- `baseHost`: the one host the connection serves. It must be a DNS hostname, not a bare IP, for the same reason as `kubernetes`.
- `secretRef`: a Secret in the same namespace holding the token. `secretKey` selects a key when the Secret has more than one.
- `config.headers`: 1 to 8 headers to inject. Each has a `name` (letters, digits and hyphens, at most 64 characters, not a reserved header, no case-insensitive duplicates) and an optional `prefix` (at most 256 characters). The injected value is the prefix followed by the secret. When `headers` is omitted the gateway sends `Authorization: Bearer <secret>`. Every header uses the same secret.
- `config.placeholderEnv`: optional name of an environment variable the sandbox sets to a placeholder, so a client such as npm (`_authToken=${NPM_TOKEN}`) sends the header at all. The gateway replaces the placeholder with the real secret. The name is an identifier of at most 128 characters and cannot be a loader or process variable such as `PATH` or `LD_PRELOAD`, or start with `KORA_`.
- `config.gitBasicUser`: optional user name for git over HTTPS. A git clone, fetch or push through the connection then sends the secret as the HTTP Basic password of this user, and every other request sends the configured headers. Use it for a git host that refuses a bearer token on git, such as GitLab. The name has at most 64 printable ASCII characters and no space or colon.

Other keys under `config` are rejected. The connection grants `connection:<name>:read` for `GET` and `HEAD` and `connection:<name>:write` for `POST`, `PUT`, `PATCH` and `DELETE`. On a connection with `gitBasicUser`, a git fetch or clone needs `read`, and a git push needs `write`. To rotate the token, update the Secret.

### slack_bot

Holds a Slack integration's bot token for kora's own components. A `slack_bot` connection comes from a Slack `Integration` that sets `slack.botTokenRef`, and the cluster refuses one declared on its own. It serves no host and has no actions. An agent connector on it grants nothing. Agents reach Slack through the Slack MCP server. See [Connect GitHub, Slack, Plane, GitLab and Atlassian](integrations.md).

See [connectivity](../architecture/connectivity.md) and [egress gateway](../architecture/egress-gateway.md) for how credentials are brokered.
