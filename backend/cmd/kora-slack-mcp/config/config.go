// Package slackMCPConfig holds the configuration for the kora-slack-mcp binary.
package slackMCPConfig

import (
	"time"

	"github.com/runkora/kora/backend/internal/platform/config"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
)

// Config holds kora-slack-mcp configuration. Loaded from:
//  1. cmd/kora-slack-mcp/config/base.yaml      — service defaults
//  2. cmd/kora-slack-mcp/config/{env}.yaml     — env overrides (optional)
//  3. the chart-rendered /etc/kora/config/cmd/kora-slack-mcp.yaml
type Config struct {
	App struct {
		Version string `yaml:"version"`
	} `yaml:"app"`

	Server struct {
		HTTPPort            int    `yaml:"httpPort"`
		BasePath            string `yaml:"basePath"`
		ShutdownTimeoutSecs int    `yaml:"shutdownTimeoutSecs"`
	} `yaml:"server"`

	Slack struct {
		// APIURL is the Slack Web API the tools call.
		APIURL string `yaml:"apiURL"`
	} `yaml:"slack"`

	Observability struct {
		ServiceName string `yaml:"serviceName"`
	} `yaml:"observability"`

	Metrics platformmetrics.Config `yaml:"metrics"`
}

// ShutdownTimeout returns the configured graceful-shutdown timeout.
func (c *Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.Server.ShutdownTimeoutSecs) * time.Second
}

// Current holds non-secret configuration for kora-slack-mcp.
var Current = config.MustLoadService[Config]("cmd/kora-slack-mcp", config.Environment())
