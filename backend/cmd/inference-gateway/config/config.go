package config

import (
	"time"

	"github.com/runkora/kora/backend/internal/inferencegw"

	"github.com/runkora/kora/backend/internal/platform/config"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
)

// Config is the root configuration for the inference-gateway service.
//
// Values are loaded from cmd/inference-gateway/config/base.yaml, its
// {APP_ENV}.yaml overlay and the file the chart renders.
type Config struct {
	App           config.AppConfig    `yaml:"app"`
	Server        config.ServerConfig `yaml:"server"`
	Observability struct {
		ServiceName string `yaml:"serviceName"`
	} `yaml:"observability"`
	Metrics   platformmetrics.Config `yaml:"metrics"`
	Pricing   PricingConfig          `yaml:"pricing"`
	Policy    PolicyConfig           `yaml:"policy"`
	Providers ProvidersConfig        `yaml:"providers"`
	Catalog   CatalogConfig          `yaml:"catalog"`
	Identity  struct {
		// InternalURL is the in-cluster base URL for identity. The gateway
		// exchanges its SVID there for the platform token it registers routes with.
		InternalURL string `yaml:"internalURL"`
	} `yaml:"identity"`
	Agents struct {
		// InternalURL is the in-cluster base URL for kora-agents. The run usage
		// meter asks it whether the caller may read the run.
		InternalURL string `yaml:"internalURL"`
	} `yaml:"agents"`
}

// ProvidersConfig is where the gateway watches InferenceProvider resources.
type ProvidersConfig struct {
	Namespace string `yaml:"namespace"`
	// MaxDecisionTimeoutSecs caps the per-attempt System One timeout a caller
	// may ask for with X-Kora-Decision-Timeout. Callers that do not ask keep 15s.
	MaxDecisionTimeoutSecs int `yaml:"maxDecisionTimeoutSecs"`
	// BufferedTimeoutSecs bounds a buffered upstream call that reads no upstream
	// stream. Calls that accumulate a stream use the stream deadlines instead.
	BufferedTimeoutSecs int `yaml:"bufferedTimeoutSecs"`
}

// BufferedTimeout returns the buffered call deadline, defaulting to
// inferencegw.DefaultBufferedTimeout.
func (c *ProvidersConfig) BufferedTimeout() time.Duration {
	if c.BufferedTimeoutSecs <= 0 {
		return inferencegw.DefaultBufferedTimeout
	}
	return time.Duration(c.BufferedTimeoutSecs) * time.Second
}

// MaxDecisionTimeout returns the cap on a caller's System One timeout,
// defaulting to 60s. Grading asks for it to send states of up to the model's window.
func (c *ProvidersConfig) MaxDecisionTimeout() time.Duration {
	if c.MaxDecisionTimeoutSecs <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.MaxDecisionTimeoutSecs) * time.Second
}

// CatalogConfig holds the platform switches for the virtual model catalog.
type CatalogConfig struct {
	ModelLimits []inferencegw.DeploymentLimit `yaml:"modelLimits"`
	// APIAuthoring false makes every virtual model read-only through the API.
	// VirtualModel resources still project.
	APIAuthoring bool `yaml:"apiAuthoring"`
}

// PolicyConfig configures the in-process OPA policy evaluator.
type PolicyConfig struct {
	// BundleEndpoint is the base URL for the policy-service bundle API.
	// e.g. http://kora-policy-service.kora-system.svc/api/v1/policy/bundles
	BundleEndpoint         string `yaml:"bundleEndpoint"`
	BundlePollIntervalSecs int    `yaml:"bundlePollIntervalSecs"`
	// PolicyServiceURL is the base URL of the policy service.
	// Used for route registration at startup.
	// e.g. http://kora-policy-service.kora-system.svc
	PolicyServiceURL string `yaml:"policyServiceURL"`
}

// BundlePollInterval returns the configured poll interval, defaulting to 30s.
func (c *PolicyConfig) BundlePollInterval() time.Duration {
	if c.BundlePollIntervalSecs <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.BundlePollIntervalSecs) * time.Second
}

// PricingConfig configures the static pricing cache.
type PricingConfig struct {
	// RefreshIntervalSecs is how often the pricing cache refreshes.
	RefreshIntervalSecs int `yaml:"refreshIntervalSecs"`
	// SyncIntervalSecs is how often the pricing sync worker fetches upstream prices.
	SyncIntervalSecs int `yaml:"syncIntervalSecs"`
	// SourceURL is the upstream URL for the LiteLLM pricing JSON.
	SourceURL string `yaml:"sourceURL"`
}

// RefreshInterval returns the configured cache refresh interval, defaulting to 1 hour.
func (c *PricingConfig) RefreshInterval() time.Duration {
	if c.RefreshIntervalSecs <= 0 {
		return time.Hour
	}
	return time.Duration(c.RefreshIntervalSecs) * time.Second
}

// SyncInterval returns the configured sync interval, defaulting to 24 hours.
func (c *PricingConfig) SyncInterval() time.Duration {
	if c.SyncIntervalSecs <= 0 {
		return 24 * time.Hour
	}
	return time.Duration(c.SyncIntervalSecs) * time.Second
}

// ShutdownTimeout returns the server shutdown timeout as a time.Duration.
func (c *Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.Server.ShutdownTimeoutSecs) * time.Second
}

// Current is the loaded configuration singleton, populated at init time.
var Current = config.MustLoadService[Config]("cmd/inference-gateway", config.Environment())
