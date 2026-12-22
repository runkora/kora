// Command identity-proxy is the kora identity-proxy sidecar binary.
//
// It runs as an Envoy External Processing (ext_proc) gRPC server on the Unix
// socket defined in config (default: /run/kora/identity-proxy.sock). Envoy
// calls it for every outbound request from the agent pod; the proxy injects a
// platform Bearer token into the Authorization header so downstream kora
// services can verify the caller without knowing about SPIRE.
//
// Secrets and deployment-specific values are supplied via environment variables:
//
//		KORA_IDENTITY_SERVICE_URL  Full base URL of the identity service
//		                            e.g. http://kora-identity.kora-system.svc.cluster.local
//	 KORA_SVID_FILE             Public certificate path from the identity helper.
//
// All other tunables (socket path, timeouts, backoff values, service name) are
// configured in cmd/identity-proxy/config/{base,local,development,production}.yaml.
//
// See docs/adr/2026-03-21-envoy-ext-proc-sidecar-token-injection.md for the full architecture.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	identityProxyConfig "github.com/runkora/kora/backend/cmd/identity-proxy/config"
	"github.com/runkora/kora/backend/internal/identityproxy"
	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/config"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
)

func main() {
	// os.Exit is called here — outside any defers — so that deferred cleanup in
	// mainRun (observability shutdown, context cancellation) always executes.
	os.Exit(mainRun())
}

// mainRun contains the full startup/shutdown sequence and returns an exit code.
// Separating it from main() ensures deferred functions run even on fatal errors.
func mainRun() int {
	cfg := identityProxyConfig.Current

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Observability (tracing + metrics). Failure is non-fatal for a sidecar —
	// we log the error and continue without telemetry rather than refusing to start.
	logger := initLogger()
	shutdownObs, _, err := observability.Setup(ctx, observability.Config{
		ServiceName:     cfg.Observability.ServiceName,
		ServiceVersion:  cfg.App.Version,
		Environment:     config.Environment(),
		ShutdownTimeout: cfg.ShutdownTimeout(),
		Logger:          logger,
	})
	if err != nil {
		log.Printf("observability setup failed (continuing without telemetry): %v", err)
		shutdownObs = func(_ context.Context) error { return nil }
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout())
		defer cancel()
		if err := shutdownObs(shutdownCtx); err != nil {
			log.Printf("observability shutdown error: %v", err)
		}
	}()

	logger.Info(ctx, "identity-proxy starting",
		logging.Field{Key: "service", Value: cfg.Observability.ServiceName},
		logging.Field{Key: "version", Value: cfg.App.Version},
	)

	if err := run(ctx, cfg, logger); err != nil {
		logger.Error(ctx, "identity-proxy fatal error", logging.Field{Key: "error", Value: err.Error()})
		return 1
	}

	logger.Info(ctx, "identity-proxy shutdown complete")
	return 0
}

// run is the actual entrypoint so main() stays clean and errors can be returned.
func run(ctx context.Context, cfg *identityProxyConfig.Config, logger logging.Logger) error {
	// KORA_IDENTITY_SERVICE_URL must be provided at runtime — it is not in YAML
	// because it is a deployment-specific endpoint, not a tuneable default.
	identityURL := os.Getenv("KORA_IDENTITY_SERVICE_URL")
	if identityURL == "" {
		return fmt.Errorf("KORA_IDENTITY_SERVICE_URL must be set")
	}

	publicLeaf := os.Getenv("KORA_SVID_FILE")
	if publicLeaf == "" {
		return fmt.Errorf("KORA_SVID_FILE must be set")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Translate YAML config into the identityproxy package's Config type.
	proxyCfg := identityproxy.Config{
		SocketPath:            cfg.Server.SocketPath,
		ReadyTimeout:          cfg.ReadyTimeout(),
		BackoffInitial:        cfg.BackoffInitial(),
		BackoffMax:            cfg.BackoffMax(),
		PollInterval:          cfg.PollInterval(),
		RefreshThreshold:      cfg.RefreshThreshold(),
		HealthAddr:            cfg.Server.HealthAddr,
		EnvoyReadyTimeout:     cfg.EnvoyReadyTimeout(),
		DelegationNegativeTTL: cfg.DelegationNegativeTTL(),
		CollectorAuthority:    observability.CollectorAuthority(),
	}

	// Wire up the identity-proxy components.
	cache := identityproxy.NewTokenCache()
	// Envoy authenticates the connection to the identity service.
	exchanger := identityclient.NewClient(identityURL, logger)
	refresher := identityproxy.NewRefresher(cache, exchanger, logger, proxyCfg)
	// Per-run delegation token attachment (docs/adr/2026-07-23-delegated-agent-identity.md,
	// Decision 4): the same identity client retrieves each run's delegation
	// token under mesh/XFCC attestation — no bearer, exactly like /exchange.
	delegations := identityproxy.NewDelegationManager(exchanger, logger, proxyCfg)
	server := identityproxy.NewServer(cache, delegations, exchanger, refresher, logger, proxyCfg)

	// The public leaf identifies the bound agent and the sandbox run.
	go func() {
		watcher := identityproxy.NewMultiWatcher(
			refresher.OnSVIDRotation(ctx),
			delegations.SVIDWatcher(ctx),
		)
		if err := identityproxy.WatchCertificate(ctx, publicLeaf, watcher); err != nil {
			cache.Revoke()
			logger.Error(ctx, "workload certificate unavailable", logging.Field{Key: "error", Value: err.Error()})
			cancel()
		}
	}()

	// Start blocks until ctx is canceled (SIGINT/SIGTERM) or a fatal error.
	return server.Start(ctx)
}

// initLogger picks console (human-readable) or JSON logging depending on the
// log format configured in the observability package, mirroring the pattern
// used by all other kora service binaries.
func initLogger() logging.Logger {
	if observability.DefaultConfig.LogFormat == "console" {
		return logging.NewDevelopmentLogger()
	}
	return logging.NewLogger()
}
