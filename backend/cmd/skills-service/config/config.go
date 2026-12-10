// Package skillsconfig holds the configuration for the skills-service binary.
package skillsconfig

import (
	"fmt"
	"time"

	"github.com/runkora/kora/backend/internal/platform/config"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
)

// PolicyConfig configures the in-process OPA evaluator and the policy-service
// client used for route and scope registration.
type PolicyConfig struct {
	// BundleEndpoint is the base URL of the policy-service bundle API.
	BundleEndpoint         string `yaml:"bundleEndpoint"`
	BundlePollIntervalSecs int    `yaml:"bundlePollIntervalSecs"`
	// PolicyServiceURL is the base URL of the policy service.
	PolicyServiceURL string `yaml:"policyServiceURL"`
	RegisterRoutes   bool   `yaml:"registerRoutes"`
}

// BundlePollInterval returns the configured poll interval, defaulting to 30s.
func (c *PolicyConfig) BundlePollInterval() time.Duration {
	if c.BundlePollIntervalSecs <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.BundlePollIntervalSecs) * time.Second
}

// Config holds the skills-service configuration. It holds no secrets: the
// Postgres and Redis passwords come from internal/platform/storage and the App
// keys from the mounted KeysDir.
type Config struct {
	App struct {
		Version string `yaml:"version"`
	} `yaml:"app"`

	// Server serves the public API under /v1 and the internal and
	// declared-item routes under /internal.
	Server struct {
		Port                int `yaml:"port"`
		ShutdownTimeoutSecs int `yaml:"shutdownTimeoutSecs"`
	} `yaml:"server"`

	Observability struct {
		ServiceName string `yaml:"serviceName"`
	} `yaml:"observability"`

	Identity struct {
		// InternalURL is the in-cluster base URL for identity.
		InternalURL string `yaml:"internalURL"`
	} `yaml:"identity"`

	Policy PolicyConfig `yaml:"policy"`

	Metrics platformmetrics.Config `yaml:"metrics"`

	Marketplace struct {
		// SourcesPath is the mounted kora-skill-marketplaces file.
		SourcesPath string `yaml:"sourcesPath"`
		// KeysDir is the mounted kora-skill-marketplace-secrets Secret.
		KeysDir string `yaml:"keysDir"`
		// CheckIntervalSecs is how often a Marketplace's commit is checked, with 20% jitter.
		CheckIntervalSecs int `yaml:"checkIntervalSecs"`
		// FailureTTLSecs is how long a failed crawl stays cached.
		FailureTTLSecs int `yaml:"failureTTLSecs"`
		// Limits cap the crawl of one Marketplace. Zero is no cap.
		Limits struct {
			SkillsPerMarketplace       int   `yaml:"skillsPerMarketplace"`
			FilesPerSkill              int   `yaml:"filesPerSkill"`
			BytesPerFile               int64 `yaml:"bytesPerFile"`
			SkillMdBytesPerMarketplace int64 `yaml:"skillMdBytesPerMarketplace"`
			// ArchiveBytes bounds the skill files one crawl reads from a tarball.
			ArchiveBytes int64 `yaml:"archiveBytes"`
			// FallbackReads bounds the files read one by one after an abandoned tarball.
			FallbackReads int `yaml:"fallbackReads"`
			// BytesPerTenant caps the skill files a tenant's served commits hold together.
			BytesPerTenant int64 `yaml:"bytesPerTenant"`
		} `yaml:"limits"`
	} `yaml:"marketplace"`

	Skills struct {
		// RunSkillBytes caps the uncompressed file bytes of the skills one run starts with. Zero is no cap.
		RunSkillBytes int64 `yaml:"runSkillBytes"`
		// RunResolutions caps concurrent run resolutions; more wait their turn. Zero is no cap.
		RunResolutions int64 `yaml:"runResolutions"`
	} `yaml:"skills"`

	GitHub struct {
		// APIBaseURL is the GitHub API root.
		APIBaseURL string `yaml:"apiBaseURL"`
	} `yaml:"github"`
}

// ShutdownTimeout returns the server shutdown timeout.
func (c *Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.Server.ShutdownTimeoutSecs) * time.Second
}

// CheckInterval returns how often a Marketplace's commit is checked.
func (c *Config) CheckInterval() time.Duration {
	return time.Duration(c.Marketplace.CheckIntervalSecs) * time.Second
}

// FailureTTL returns how long a failed crawl stays cached.
func (c *Config) FailureTTL() time.Duration {
	return time.Duration(c.Marketplace.FailureTTLSecs) * time.Second
}

// Validate rejects settings the service cannot run with.
func (c *Config) Validate() error {
	if c.Marketplace.CheckIntervalSecs <= 0 {
		return fmt.Errorf("marketplace.checkIntervalSecs must be positive, got %d", c.Marketplace.CheckIntervalSecs)
	}
	if c.Marketplace.FailureTTLSecs <= 0 {
		return fmt.Errorf("marketplace.failureTTLSecs must be positive, got %d", c.Marketplace.FailureTTLSecs)
	}
	return nil
}

// Current holds the skills-service configuration.
var Current = config.MustLoadService[Config]("cmd/skills-service", config.Environment())
