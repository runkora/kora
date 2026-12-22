package operator

// Install-time settings the chart passes through the environment, fixed for
// the life of the process. Read by every aggregator and reconciler that
// names the system namespace.
var (
	// spireIdentity skips issuer bundle projection and bootstrap egress to the issuer.
	spireIdentity bool
	// systemNamespace is where kora's services and the aggregated registries live.
	systemNamespace = "kora-system"

	trustDomain = ""

	// platformMCPServers are the MCP servers kora runs in the system namespace
	// for an integration provider, keyed by provider.
	platformMCPServers = map[string]PlatformMCPServer{}
)

// PlatformMCPServer is an MCP server the chart runs for one integration
// provider. The operator scales its Deployment to the Integrations that use it.
type PlatformMCPServer struct {
	Provider   string
	Endpoint   string
	Deployment string
	// Replicas is the count the Deployment runs while an Integration uses it.
	Replicas int32
}

// Settings are the install-time values main wires in before starting the manager.
type Settings struct {
	SPIRE              bool
	SystemNamespace    string
	TrustDomain        string
	PlatformMCPServers []PlatformMCPServer
}

// Apply sets the package-level install settings. Call once, before any
// reconciler or aggregator is constructed.
func Apply(s Settings) {
	spireIdentity = s.SPIRE
	if s.SystemNamespace != "" {
		systemNamespace = s.SystemNamespace
	}
	if s.TrustDomain != "" {
		trustDomain = s.TrustDomain
	}
	platformMCPServers = map[string]PlatformMCPServer{}
	for _, p := range s.PlatformMCPServers {
		platformMCPServers[p.Provider] = p
	}
}
