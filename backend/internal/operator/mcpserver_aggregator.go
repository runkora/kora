// MCP server aggregator (Phase 3 — MCP Tool Gateway).
//
// The tool-gateway runs in kora-system but needs every MCP server's endpoint —
// the platform-global ones (kora-system) and each tenant's own (tenant
// namespaces). Pods can only mount ConfigMaps from their own namespace, so the
// operator aggregates every MCPServer CR across all namespaces into one
// kora-system ConfigMap the gateway mounts:
//
//   - ConfigMap kora-mcp-servers — one data key, servers.json, a JSON array of
//     registry entries (tenant_id, name, endpoint, transport,
//     reintrospect_interval_seconds, caller_identity, auth_headers,
//     auth_connection). Non-secret
//     metadata only.
//   - Secret kora-mcp-server-secrets — the values auth_headers refer to,
//     copied from Secrets in each MCPServer's namespace (mcpserver_auth.go).
//   - ServiceEntries mcp-server-<host> — one per external endpoint host
//     (mcpserver_serviceentry.go).
//
// This mirrors connection_aggregator.go: the egress gateway already receives its
// per-tenant connection registry this way, so MCP servers take the same path
// rather than inventing a second one. The aggregator is purely Kubernetes-facing
// — it makes no MCP-protocol calls and no policy-service calls. Introspection
// and scope publishing are the gateway's job, not the operator's.
//
// See docs/adr/2026-06-29-mcp-server-registration-and-introspection.md.
package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	// aggregatedMCPServersConfigMapName is the ConfigMap in kora-system that
	// collects every active MCP server's registry metadata. Its single data key
	// is servers.json — the JSON array the tool-gateway's registry reader parses.
	aggregatedMCPServersConfigMapName = "kora-mcp-servers"

	// aggregatedMCPServersConfigMapKey is the data key within the ConfigMap.
	aggregatedMCPServersConfigMapKey = "servers.json"
)

// Spec validation sentinels — surfaced in MCPServerStatus and used by the
// aggregator to exclude invalid servers from the registry.
var (
	// ErrMCPServerNoEndpoint is returned when spec.endpoint is empty.
	ErrMCPServerNoEndpoint = errors.New("spec.endpoint is required")
	// ErrMCPServerBadEndpoint is returned for an endpoint that does not parse,
	// carries userinfo or ends in an empty query. Credentials in the URL would
	// reach logs and errors. The message never repeats the endpoint. A query
	// string is checked with the owning Integration in checkEndpointQuery.
	ErrMCPServerBadEndpoint = errors.New("spec.endpoint must be a URL with no userinfo and no empty query")
	// ErrMCPServerWorkloadEndpoint excludes endpoints the standalone gateway cannot dial.
	ErrMCPServerWorkloadEndpoint = fmt.Errorf("spec.endpoint must use HTTP to a Service in the same namespace with a valid port other than %d or %d", envoyProbePort, identityProbePort)
	// ErrMCPServerBadTransport is returned for an unsupported transport.
	ErrMCPServerBadTransport = errors.New("unsupported transport (only streamable-http)")
	// ErrMCPServerForwardNotGlobal is returned when a tenant-namespaced CR sets
	// callerIdentity: forward — forward is global-only.
	ErrMCPServerForwardNotGlobal = errors.New("callerIdentity: forward is valid only on global (kora-system) servers")
	// ErrMCPServerNoWorkloadSelector is returned when spec.workload is present
	// with no selector, which would classify every pod in the namespace.
	ErrMCPServerNoWorkloadSelector = errors.New("spec.workload.selector is required when spec.workload is set")
	// ErrMCPServerNameTooLong is returned for a name that cannot be a label
	// value. The generated policies carry the name in a label, so a longer one
	// would be rejected by the API server when the policy is written.
	ErrMCPServerNameTooLong = fmt.Errorf("metadata.name must be at most %d characters", maxLabelValueLength)
)

// maxLabelValueLength is the Kubernetes limit on a label value, which is
// shorter than the limit on an object name.
const maxLabelValueLength = 63

// mcpServerRegistryEntry is one element of servers.json — the runtime contract
// the tool-gateway's introspection worker agrees on. tenant_id is "" for global
// (kora-system) servers and the owning KoraTenant name for tenant servers.
type mcpServerRegistryEntry struct {
	TenantID                    string `json:"tenant_id"`
	Name                        string `json:"name"`
	DisplayName                 string `json:"display_name,omitempty"`
	Description                 string `json:"description,omitempty"`
	Endpoint                    string `json:"endpoint"`
	Transport                   string `json:"transport"`
	ReintrospectIntervalSeconds int    `json:"reintrospect_interval_seconds"`
	CallerIdentity              string `json:"caller_identity"`
	// WorkloadID binds a tenant MCP workload to its exact SPIFFE URI.
	WorkloadID string `json:"workload_id,omitempty"`
	// AuthHeaders reference values in the kora-mcp-server-secrets Secret.
	AuthHeaders []mcpAuthHeaderEntry `json:"auth_headers,omitempty"`
	// AuthConnection names the Connection in the same tenant that the
	// tool-gateway asks the egress gateway to mint the credential from.
	AuthConnection string `json:"auth_connection,omitempty"`
	// Headers are spec.headers, whose values are not secret.
	Headers []MCPServerHeader `json:"headers,omitempty"`
	// IntegrationNamespace is the namespace of the Integration that projects
	// the server. The tool-gateway holds such a server's endpoint to public
	// addresses and Services of that namespace.
	IntegrationNamespace string `json:"integration_namespace,omitempty"`
	// EndpointPins is that Integration's status.endpointPins: the verified
	// address of each in-namespace Service host it declares.
	EndpointPins map[string]string `json:"endpoint_pins,omitempty"`
	// Integration names the Integration that projects the server with its
	// current endpoint. The console shows it, and it grants nothing.
	Integration string `json:"integration,omitempty"`

	namespace string
	server    *MCPServer
}

// mcpAuthHeaderEntry is one credential header in servers.json. It never holds
// the value.
type mcpAuthHeaderEntry struct {
	Name      string `json:"name"`
	Prefix    string `json:"prefix,omitempty"`
	SecretKey string `json:"secret_key"`
}

// MCPServerAggregator reads every MCPServer CR across all namespaces and renders
// the aggregated kora-mcp-servers ConfigMap in kora-system. Re-run on every
// MCPServer reconcile so a newly-applied server appears in the gateway's mount
// within a kubelet projection-update cycle.
type MCPServerAggregator struct {
	client client.Client
	logger logging.Logger
}

// NewMCPServerAggregator creates an MCPServerAggregator backed by the provided
// client.
func NewMCPServerAggregator(c client.Client, logger logging.Logger) *MCPServerAggregator {
	return &MCPServerAggregator{client: c, logger: logger}
}

// Sync collects every valid MCP server's registry entry and upserts the
// aggregated ConfigMap. Servers with an invalid spec, or in a namespace with no
// active owning tenant, are skipped — logged and continued, never failing the
// whole batch — so one misconfigured server cannot stall every other server's
// registration.
func (a *MCPServerAggregator) Sync(ctx context.Context) error {
	nsToTenant, err := a.activeTenantNamespaces(ctx)
	if err != nil {
		return fmt.Errorf("map tenant namespaces: %w", err)
	}

	entries, err := a.collect(ctx, nsToTenant)
	if err != nil {
		return fmt.Errorf("collect MCP servers: %w", err)
	}

	credentials, readErr := a.collectCredentials(ctx, entries)
	// The Secret goes first, so the registry rarely names a key the gateway has
	// not been given. A failed Secret read or write still lets the registry update.
	secretErr := a.upsertMCPServerSecret(ctx, credentials)
	if err := a.upsertConfigMap(ctx, entries); err != nil {
		return err
	}
	if err := a.syncServiceEntries(ctx, entries); err != nil {
		return err
	}
	return errors.Join(readErr, secretErr, a.scalePlatformServers(ctx, entries))
}

// collectCredentials reads every registered server's credential values. An
// unavailable value is left out and logged. A failed read keeps the value
// already aggregated and is returned, so the reconcile retries.
func (a *MCPServerAggregator) collectCredentials(ctx context.Context, entries []mcpServerRegistryEntry) (map[string][]byte, error) {
	previous := a.aggregatedCredentials(ctx)
	data := make(map[string][]byte)
	var readErrs []error
	for _, e := range entries {
		if e.server == nil || e.server.Spec.Auth == nil {
			continue
		}
		for _, h := range e.server.Spec.Auth.Headers {
			key := mcpSecretKey(e.namespace, e.Name, h.Name)
			v, err := readMCPCredential(ctx, a.client, e.namespace, h.SecretRef)
			switch {
			case err == nil:
				data[key] = v
			case errors.Is(err, ErrMCPCredentialUnavailable):
				a.logger.Warn(ctx, "MCPServer credential unavailable",
					logging.Field{Key: "mcpserver", Value: e.Name},
					logging.Field{Key: "namespace", Value: e.namespace},
					logging.Field{Key: "reason", Value: err.Error()},
				)
			default:
				if v, ok := previous[key]; ok {
					data[key] = v
				}
				readErrs = append(readErrs, fmt.Errorf("MCPServer %s/%s: %w", e.namespace, e.Name, err))
			}
		}
	}
	return data, errors.Join(readErrs...)
}

// aggregatedCredentials returns the values currently in the aggregated Secret,
// or nil when it cannot be read.
func (a *MCPServerAggregator) aggregatedCredentials(ctx context.Context) map[string][]byte {
	s := &corev1.Secret{}
	if err := a.client.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServerSecretsName}, s); err != nil {
		return nil
	}
	return s.Data
}

// activeTenantNamespaces builds a namespace -> tenant_id map for active tenants
// that hold their namespace. Suspended tenants are excluded so the gateway will not introspect their
// servers — matching the connection aggregator's behavior. The kora-system
// namespace is handled separately (global, tenant_id "").
func (a *MCPServerAggregator) activeTenantNamespaces(ctx context.Context) (map[string]string, error) {
	list := &KoraTenantList{}
	if err := a.client.List(ctx, list); err != nil {
		return nil, fmt.Errorf("list KoraTenants: %w", err)
	}
	out := make(map[string]string, len(list.Items))
	for _, t := range servedTenants(list.Items) {
		out[tenantNamespace(&t)] = t.Name
	}
	return out, nil
}

// collect lists every MCPServer CR cluster-wide and delegates to the pure
// buildMCPRegistry, logging the servers it excluded.
func (a *MCPServerAggregator) collect(ctx context.Context, nsToTenant map[string]string) ([]mcpServerRegistryEntry, error) {
	list := &MCPServerList{}
	if err := a.client.List(ctx, list); err != nil {
		return nil, fmt.Errorf("list MCPServers: %w", err)
	}

	// The Integration rules read the Integration and the Connection, so they run before the pure build.
	servers, refused := make([]MCPServer, 0, len(list.Items)), []mcpServerSkip(nil)
	for i := range list.Items {
		srv := &list.Items[i]
		switch err := checkIntegrationRules(ctx, a.client, srv); {
		case refusedByIntegrationRules(err):
			refused = append(refused, mcpServerSkip{srv.Name, srv.Namespace, err.Error()})
		case err != nil:
			return nil, fmt.Errorf("MCPServer %s/%s: %w", srv.Namespace, srv.Name, err)
		default:
			servers = append(servers, *srv)
		}
	}

	entries, skipped := buildMCPRegistry(servers, nsToTenant)
	for _, s := range append(refused, skipped...) {
		a.logger.Warn(ctx, "MCPServer excluded from registry",
			logging.Field{Key: "mcpserver", Value: s.Name},
			logging.Field{Key: "namespace", Value: s.Namespace},
			logging.Field{Key: "reason", Value: s.Reason},
		)
	}
	// An Integration's server is dialed only at the addresses the Integration verified.
	for i := range entries {
		e := &entries[i]
		if e.IntegrationNamespace == "" {
			continue
		}
		integ := &Integration{}
		if err := a.client.Get(ctx, client.ObjectKey{Namespace: e.namespace, Name: e.Name}, integ); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("get Integration %s/%s: %w", e.namespace, e.Name, err)
		}
		e.EndpointPins = integ.Status.EndpointPins
		owner, want, err := projection(ctx, a.client, e.server)
		if err != nil {
			return nil, err
		}
		if owner != nil && want.mcpServer != nil && want.mcpServer.Endpoint == e.Endpoint {
			e.Integration = owner.Name
		}
	}
	return entries, nil
}

// mcpServerSkip records an MCPServer left out of the registry and why.
type mcpServerSkip struct {
	Name      string
	Namespace string
	Reason    string
}

// buildMCPRegistry is the pure core of aggregation: given every MCPServer CR and
// the active-tenant namespace map, it resolves each server's tenant_id (global
// "" for kora-system, the owning tenant otherwise), validates the spec, and
// returns the sorted registry entries plus the excluded servers (with reasons).
// A server is excluded when its namespace has no active owning tenant
// (orphaned/suspended) or its spec is invalid. The servers have passed
// checkIntegrationRules.
func buildMCPRegistry(servers []MCPServer, nsToTenant map[string]string) ([]mcpServerRegistryEntry, []mcpServerSkip) {
	var entries []mcpServerRegistryEntry
	var skipped []mcpServerSkip

	for i := range servers {
		srv := &servers[i]

		tenantID, ok := resolveTenantID(srv.Namespace, nsToTenant)
		if !ok {
			skipped = append(skipped, mcpServerSkip{srv.Name, srv.Namespace, "no active tenant for namespace"})
			continue
		}

		if err := validateMCPServerSpec(srv.Spec, srv.Name, srv.Namespace); err != nil {
			skipped = append(skipped, mcpServerSkip{srv.Name, srv.Namespace, err.Error()})
			continue
		}

		authConnection := ""
		if srv.Spec.Auth != nil {
			authConnection = srv.Spec.Auth.Connection
		}
		integrationNamespace := ""
		if integrationOwner(srv) != nil {
			integrationNamespace = srv.Namespace
		}
		workloadID := ""
		if standalone && tenantID != "" && srv.Spec.Workload != nil {
			workloadID = srv.workloadSpiffeID()
		}
		entries = append(entries, mcpServerRegistryEntry{
			WorkloadID:                  workloadID,
			IntegrationNamespace:        integrationNamespace,
			TenantID:                    tenantID,
			Name:                        srv.Name,
			DisplayName:                 srv.Spec.DisplayName,
			Description:                 srv.Spec.Description,
			Endpoint:                    srv.Spec.Endpoint,
			Transport:                   effectiveTransport(srv.Spec.Transport),
			ReintrospectIntervalSeconds: srv.Spec.ReintrospectIntervalSeconds,
			CallerIdentity:              effectiveCallerIdentity(srv.Spec.CallerIdentity),
			AuthHeaders:                 authHeaderEntries(srv),
			AuthConnection:              authConnection,
			Headers:                     srv.Spec.Headers,
			namespace:                   srv.Namespace,
			server:                      srv,
		})
	}

	// Stable order so the rendered ConfigMap doesn't churn on every reconcile
	// purely from list iteration order.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].TenantID != entries[j].TenantID {
			return entries[i].TenantID < entries[j].TenantID
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, skipped
}

// authHeaderEntries lists srv's credential headers for servers.json.
func authHeaderEntries(srv *MCPServer) []mcpAuthHeaderEntry {
	if srv.Spec.Auth == nil || len(srv.Spec.Auth.Headers) == 0 {
		return nil
	}
	out := make([]mcpAuthHeaderEntry, 0, len(srv.Spec.Auth.Headers))
	for _, h := range srv.Spec.Auth.Headers {
		out = append(out, mcpAuthHeaderEntry{Name: h.Name, Prefix: h.Prefix, SecretKey: mcpSecretKey(srv.Namespace, srv.Name, h.Name)})
	}
	return out
}

// resolveTenantID returns the tenant_id for an MCPServer namespace: "" for the
// global kora-system namespace, the owning tenant's name for a tenant
// namespace. Returns (_, false) for a namespace with no active owning tenant.
func resolveTenantID(namespace string, nsToTenant map[string]string) (string, bool) {
	if namespace == systemNamespace {
		return "", true
	}
	tenantID, ok := nsToTenant[namespace]
	return tenantID, ok
}

// validateMCPServerSpec checks an MCPServer spec against the name and namespace
// it was applied under. It is the single source of truth for both the per-CR
// Status the reconciler sets and the aggregator's include/exclude decision.
// It accepts a query string. Every caller also runs checkIntegrationRules.
func validateMCPServerSpec(spec MCPServerSpec, name, namespace string) error {
	if len(name) > maxLabelValueLength {
		return ErrMCPServerNameTooLong
	}
	if err := validateMCPServerEndpoint(spec, namespace); err != nil {
		return err
	}
	if spec.Transport != "" && spec.Transport != transportStreamableHTTP {
		return fmt.Errorf("%w: %q", ErrMCPServerBadTransport, spec.Transport)
	}
	// forward is global-only: a tenant admin holds CR-apply RBAC in their own
	// namespace, so a tenant CR setting forward could harvest every caller's
	// full-power token via a pod they control. Reject it structurally.
	if spec.CallerIdentity == CallerIdentityForward && namespace != systemNamespace {
		return ErrMCPServerForwardNotGlobal
	}
	// A workload block with no selector would classify every pod in the
	// namespace, stripping enforcement from the agents there.
	if spec.Workload != nil && len(spec.Workload.Selector) == 0 {
		return ErrMCPServerNoWorkloadSelector
	}
	if err := validateMCPServerHeaders(spec); err != nil {
		return err
	}
	return validateMCPServerAuth(spec)
}

func validateMCPServerEndpoint(spec MCPServerSpec, namespace string) error {
	if spec.Endpoint == "" {
		return ErrMCPServerNoEndpoint
	}
	if standalone && namespace != systemNamespace && spec.Workload != nil {
		_, err := standaloneMCPPort(spec.Endpoint, namespace)
		return err
	}
	if u, err := url.Parse(spec.Endpoint); err != nil || u.User != nil || u.ForceQuery {
		return ErrMCPServerBadEndpoint
	}
	return nil
}

// effectiveTransport defaults an empty transport to streamable-http.
func effectiveTransport(t string) string {
	if t == "" {
		return transportStreamableHTTP
	}
	return t
}

// effectiveCallerIdentity defaults an empty caller identity to "none".
func effectiveCallerIdentity(c string) string {
	if c == "" {
		return CallerIdentityNone
	}
	return c
}

// upsertConfigMap creates or patches the aggregated MCP servers ConfigMap.
// Skipped if unchanged to avoid spurious kubelet projection updates.
func (a *MCPServerAggregator) upsertConfigMap(ctx context.Context, entries []mcpServerRegistryEntry) error {
	// Normalize nil to an empty slice so an empty registry renders "[]" rather
	// than "null" — the gateway's reader always parses a JSON array.
	if entries == nil {
		entries = []mcpServerRegistryEntry{}
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal MCP server registry: %w", err)
	}
	registryJSON := string(raw)

	existing := &corev1.ConfigMap{}
	getErr := a.client.Get(ctx, client.ObjectKey{
		Namespace: systemNamespace,
		Name:      aggregatedMCPServersConfigMapName,
	}, existing)

	switch {
	case apierrors.IsNotFound(getErr):
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      aggregatedMCPServersConfigMapName,
				Namespace: systemNamespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "kora-operator",
					"runkora.io/component":         "mcp-servers",
				},
			},
			Data: map[string]string{aggregatedMCPServersConfigMapKey: registryJSON},
		}
		if err := a.client.Create(ctx, cm); err != nil {
			return fmt.Errorf("create %s ConfigMap: %w", aggregatedMCPServersConfigMapName, err)
		}
		a.logger.Info(ctx, "created aggregated MCP servers ConfigMap",
			logging.Field{Key: "configmap", Value: aggregatedMCPServersConfigMapName},
			logging.Field{Key: "namespace", Value: systemNamespace},
			logging.Field{Key: "servers", Value: len(entries)},
		)
		return nil
	case getErr != nil:
		return fmt.Errorf("get %s ConfigMap: %w", aggregatedMCPServersConfigMapName, getErr)
	default:
		if existing.Data[aggregatedMCPServersConfigMapKey] == registryJSON {
			a.logger.Debug(ctx, "aggregated MCP servers unchanged, skipping update")
			return nil
		}
		// Two controllers share this aggregator; the lock turns a stale
		// writer into a conflict and requeue instead of a silent overwrite.
		patch := client.MergeFromWithOptions(existing.DeepCopy(), client.MergeFromWithOptimisticLock{})
		if existing.Data == nil {
			existing.Data = make(map[string]string)
		}
		existing.Data[aggregatedMCPServersConfigMapKey] = registryJSON
		if err := a.client.Patch(ctx, existing, patch); err != nil {
			return fmt.Errorf("patch %s ConfigMap: %w", aggregatedMCPServersConfigMapName, err)
		}
		a.logger.Info(ctx, "updated aggregated MCP servers ConfigMap",
			logging.Field{Key: "configmap", Value: aggregatedMCPServersConfigMapName},
			logging.Field{Key: "namespace", Value: systemNamespace},
			logging.Field{Key: "servers", Value: len(entries)},
		)
		return nil
	}
}
