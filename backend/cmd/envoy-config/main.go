// Command envoy-config renders the standalone proxy bootstrap in an init container.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/runkora/kora/backend/internal/platform/envoyconfig"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func main() {
	var c envoyconfig.Config
	flag.StringVar(&c.SystemNamespace, "system-namespace", "", "namespace of platform services")
	flag.StringVar(&c.TrustDomain, "trust-domain", "", "SPIFFE trust domain")
	dst := flag.String("output", "/etc/kora/envoy/bootstrap.json", "bootstrap file")
	flag.Parse()
	if err := render(c, *dst); err != nil {
		logging.NewLogger().Error(context.Background(), "render proxy bootstrap", logging.Field{Key: "error", Value: err.Error()})
		os.Exit(1)
	}
}

func render(c envoyconfig.Config, dst string) error {
	switch {
	case os.Getenv("COMPONENT") != "" && os.Getenv("MCP_SERVICE") != "":
		return errors.New("ambiguous proxy role: both COMPONENT and MCP_SERVICE are set")
	case os.Getenv("COMPONENT") != "":
		c.Component = os.Getenv("COMPONENT")
		if c.Component == "ingress-gateway" {
			c.Edge = new(envoyconfig.Edge)
			if err := json.Unmarshal([]byte(os.Getenv("EDGE_CONFIG")), c.Edge); err != nil {
				return fmt.Errorf("parse EDGE_CONFIG: %w", err)
			}
		}
	case os.Getenv("MCP_SERVICE") != "":
		c.Component = envoyconfig.TenantService
		port, err := strconv.Atoi(os.Getenv("MCP_PORT"))
		if err != nil {
			return fmt.Errorf("parse MCP_PORT: %w", err)
		}
		c.MCPPort = port
	case os.Getenv("WORKLOAD_ROLE") == "sandbox":
		c.Component = envoyconfig.Sandbox
	case os.Getenv("POOL") != "" || os.Getenv("AGENT") != "":
		c.Component = envoyconfig.SessionManager
	default:
		return errors.New("missing proxy role: set COMPONENT, MCP_SERVICE, WORKLOAD_ROLE=sandbox, POOL or AGENT")
	}
	data, err := envoyconfig.Render(c)
	if err != nil {
		return fmt.Errorf("build bootstrap: %w", err)
	}
	if err := os.WriteFile(dst, data, 0600); err != nil {
		return fmt.Errorf("write bootstrap: %w", err)
	}
	return nil
}
