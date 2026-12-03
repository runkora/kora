package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	ic "github.com/runkora/kora/backend/cmd/identity/config"
	"github.com/runkora/kora/backend/internal/identity"
	"github.com/runkora/kora/backend/internal/platform/api"
	atlassianclient "github.com/runkora/kora/backend/internal/platform/clients/atlassian"
	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	gitlabclient "github.com/runkora/kora/backend/internal/platform/clients/gitlab"
	planeclient "github.com/runkora/kora/backend/internal/platform/clients/plane"
	policyclient "github.com/runkora/kora/backend/internal/platform/clients/policy"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/config"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	atlassianint "github.com/runkora/kora/backend/internal/platform/integrations/atlassian"
	githubint "github.com/runkora/kora/backend/internal/platform/integrations/github"
	gitlabint "github.com/runkora/kora/backend/internal/platform/integrations/gitlab"
	planeint "github.com/runkora/kora/backend/internal/platform/integrations/plane"
	slackint "github.com/runkora/kora/backend/internal/platform/integrations/slack"
	"github.com/runkora/kora/backend/internal/platform/logging"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

func main() {
	if err := realMain(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

// realMain contains the full startup sequence. Returning an error from here
// ensures all deferred cleanups run before os.Exit is called in main.
func realMain() error {
	// Use a signal-cancellable context so background goroutines (e.g. the
	// tenant registry file watcher) stop cleanly on SIGTERM / SIGINT.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Initialize observability with deferred cleanup.
	shutdownObservability, err := initObservability(ctx)
	if err != nil {
		return fmt.Errorf("setup observability: %w", err)
	}
	defer shutdownObservability()

	// Create logger.
	logger := initLogger()
	logger.Info(ctx, "Identity service starting", logging.Field{Key: "version", Value: ic.Current.App.Version})

	// Initialize the metrics pipeline (OTLP, if configured, and/or a
	// Prometheus /metrics endpoint, if enabled) with deferred cleanup.
	metrics, err := platformmetrics.Setup(ctx, ic.Current.Metrics, observability.Config{
		ServiceName:    ic.Current.Observability.ServiceName,
		ServiceVersion: ic.Current.App.Version,
		Environment:    config.Environment(),
	}, ic.Current.Observability.ServiceName, logger)
	if err != nil {
		return fmt.Errorf("setup metrics: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), ic.Current.Metrics.ShutdownTimeout())
		defer cancel()
		metrics.Shutdown(shutdownCtx, logger)
	}()

	// Trusted-host allowlist for host-derived OAuth discovery metadata (ADR 2026-07-04).
	api.ConfigureTrustedHosts(ic.Current.PublicHosts)

	// Initialize storage backends (Postgres + Redis) from a single config load.
	db, redis, err := initStorage(ctx, logger)
	if err != nil {
		return fmt.Errorf("initialize storage: %w", err)
	}
	defer db.Close()
	defer redis.Close() //nolint:errcheck

	// Create HTTP server with wired controllers.
	server, err := initServer(ctx, logger, db, redis, metrics)
	if err != nil {
		return fmt.Errorf("initialize server: %w", err)
	}

	// Run server until context is canceled (SIGTERM / SIGINT).
	run(ctx, logger, server, metrics)
	return nil
}

// initObservability sets up OTEL tracing and returns a cleanup function.
func initObservability(ctx context.Context) (func(), error) {
	shutdown, err := observability.Setup(ctx, observability.Config{
		ServiceName:     ic.Current.Observability.ServiceName,
		ServiceVersion:  ic.Current.App.Version,
		Environment:     config.Environment(),
		ShutdownTimeout: ic.Current.ShutdownTimeout(),
	})
	if err != nil {
		return nil, err
	}

	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), ic.Current.ShutdownTimeout())
		defer cancel()
		if err := shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "Error shutting down observability: %v\n", err)
		}
	}, nil
}

// initLogger creates the appropriate logger based on environment.
func initLogger() logging.Logger {
	if observability.DefaultConfig.LogFormat == "console" {
		return logging.NewDevelopmentLogger()
	}
	return logging.NewLogger()
}

// initStorage loads all storage configuration from a single YAML file and initializes
// both the PostgreSQL connection pool and the Redis client.
func initStorage(ctx context.Context, logger logging.Logger) (*storage.DB, *storage.RedisClient, error) {
	cfg, err := storage.LoadStorageConfig()
	if err != nil {
		return nil, nil, err
	}

	db, err := storage.New(ctx, &cfg.Postgres, logger)
	if err != nil {
		return nil, nil, err
	}
	logger.Info(ctx, "Database initialized successfully")

	rc, err := storage.NewRedis(ctx, &cfg.Redis, logger)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	logger.Info(ctx, "Redis initialized successfully")

	return db, rc, nil
}

// initControllers wires up repositories, services, and controllers for the
// identity service. ctx is passed through because the identity service performs
// OIDC provider discovery eagerly during construction.
func initControllers(ctx context.Context, logger logging.Logger, db *storage.DB, redis *storage.RedisClient) ([]api.Controller, error) {
	identityCfg, err := identity.LoadConfig()
	if err != nil {
		return nil, err
	}

	pool := storage.NewPool(db.Pool())
	sessionRepo := identity.NewPostgresSessionRepository(pool)
	refreshRepo := identity.NewPostgresRefreshTokenRepository(pool)
	blocklist := identity.NewRedisJTIBlocklistRepository(redis)
	authCodeRepo := identity.NewRedisAuthCodeRepository(redis.Client())
	clientRepo := identity.NewRedisClientRepository(redis.Client())
	patRepo := identity.NewPostgresPATRepository(pool)
	profileRepo := identity.NewPostgresUserProfileRepository(pool)
	prefsRepo := identity.NewPostgresUserPreferencesRepository(pool)
	delegationRepo := identity.NewPostgresDelegationRepository(pool)
	agentRegistry := identity.NewPostgresAgentRegistry(pool)

	// Policy service integration for PAT grant management and scope validation.
	policySvcURL := ic.Current.PolicyServiceURL

	// The policy client needs a token func, but the token func needs the identity
	// service (to call SystemToken). Break the circular dependency with a lazy
	// closure that is only invoked at request time, after svc is constructed.
	var svc *identity.Service
	policyClient := policyclient.NewClient(policySvcURL, func(ctx context.Context) (string, error) {
		return svc.SystemToken(ctx)
	}, logger)

	bundleEndpoint := policySvcURL + "/api/v1/policy/bundles"
	policyEval := policy.NewEvaluator(bundleEndpoint, 30*time.Second, logger)
	policyEval.Start(ctx)

	// XFCCPrincipalExtractor reads the Envoy-injected x-forwarded-client-cert
	// header after mTLS termination. In local development, callers simply set
	// the header directly — no stub or special dev path needed
	// (docs/adr/2026-03-05-spiffe-spire-workload-attestation.md, docs/adr/2026-03-05-universal-gateway-policy-enforcement.md, docs/adr/2026-03-05-service-mesh-and-network-enforcement-infrastructure.md).
	extractor := &identity.XFCCPrincipalExtractor{}

	svc, err = identity.NewService(
		ctx,
		identityCfg,
		sessionRepo,
		refreshRepo,
		blocklist,
		authCodeRepo,
		clientRepo,
		patRepo,
		profileRepo,
		prefsRepo,
		delegationRepo,
		agentRegistry,
		policyClient,
		policyEval,
		extractor,
		logger,
	)
	if err != nil {
		return nil, err
	}

	// Triggers moved to the kora-triggers binary: inbound webhook ingestion is
	// the platform's only unauthenticated, internet-reachable surface and must
	// not share a process with the token authority. identity still mints each
	// trigger's SERVICE token, now over the mesh via the internal service-token
	// endpoint. See docs/adr/2026-06-20-extended-trigger-types.md, Decision 1.

	// Publish identity's routes and scope vocabulary, and keep them published
	// across policy-service restarts. The edge and the agent-pod OPA sidecars
	// admit identity calls only on these routes.
	scopeClient := routescopes.NewClient(policySvcURL, svc.SystemToken, logger)
	go routescopes.KeepRegistered(ctx, logger, identity.ServiceName, func(ctx context.Context) error {
		return scopeClient.Register(ctx, identity.ServiceName, identityRoutes(), identityScopes())
	})

	controller := identity.NewController(svc, policyEval, identityRoutes(), ic.Current.Server.BasePath, logger)
	links := identity.NewLinkService(
		identity.NewIntegrationRegistry(identityCfg.Registry.IntegrationsPath, identityCfg.Registry.IntegrationSecretsPath, logger),
		linkProviders(logger),
		identity.NewRedisLinkStateStore(redis.Client()),
		identity.NewPostgresIntegrationLinkRepository(pool),
		identityCfg.IntegrationLinks.CallbackURL,
		svc.IsPlatformToken,
		logger,
	)
	return []api.Controller{controller, identity.NewLinkController(controller, links, logger)}, nil
}

// linkProviders pairs each integration's sign-in with a reader that completes
// it. The reader's client is bound to the integration's namespace and pins.
func linkProviders(logger logging.Logger) identity.LinkProviders {
	readers := map[string]func(namespace string, pins map[string]string) integrations.AccountReader{
		githubint.Provider: func(ns string, pins map[string]string) integrations.AccountReader {
			return githubint.NewAccountReader(ghclient.NewSignInClient(logger, ns, pins))
		},
		slackint.Provider: func(ns string, pins map[string]string) integrations.AccountReader {
			return slackint.NewAccountReader(slackclient.NewClient(logger, ns, pins))
		},
		planeint.Provider: func(ns string, pins map[string]string) integrations.AccountReader {
			return planeint.NewAccountReader(planeclient.NewClient(logger, ns, pins))
		},
		gitlabint.Provider: func(ns string, pins map[string]string) integrations.AccountReader {
			return gitlabint.NewAccountReader(gitlabclient.NewClient(logger, ns, pins))
		},
		atlassianint.Provider: func(ns string, pins map[string]string) integrations.AccountReader {
			return atlassianint.NewAccountReader(atlassianclient.NewClient(logger, ns, pins))
		},
	}
	return func(provider, namespace string, pins map[string]string) (identity.LinkProvider, bool) {
		def, known := integrations.ByProvider(provider)
		reader, ok := readers[provider]
		if !known || !ok || def.Accounts == nil {
			return identity.LinkProvider{}, false
		}
		return identity.LinkProvider{OAuth: def.Accounts.OAuth(integrations.Endpoints{}), Reader: reader(namespace, pins)}, true
	}
}

// identityScopes returns the scope vocabulary identity owns.
func identityScopes() []routescopes.ScopeDeclaration {
	return []routescopes.ScopeDeclaration{
		{Scope: identity.UsersReadScope, ResourceType: "identity", PathSegments: []string{"users"}, Action: "read", Description: "List the users in the tenant and read any user's profile"},
	}
}

// identityRoutes returns the static route → required-scope bindings for the
// identity service. The map covers ONLY the authenticated routes (PAT
// management, user profile resolution) — the unauthenticated routes (device,
// session, exchange, JWKS, tenant discovery) are registered directly with
// mux.Handle in handlers.go Boot and never reach ScopeEnforcementMiddleware.
//
// RequiredScope "" means any authenticated caller. Listing users needs
// identity:users:read. Reading one profile and resolving names by id
// (/users/names) are authenticated-only at the route; the handler requires the
// scope for anyone else's full profile.
func identityRoutes() []routescopes.RouteScope {
	return []routescopes.RouteScope{
		{PathPrefix: "/api/v1/identity/tokens", Method: "POST", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/tokens", Method: "GET", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/tokens", Method: "PATCH", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/tokens", Method: "DELETE", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/users", Method: "GET", RequiredScope: identity.UsersReadScope},
		{PathPrefix: "/api/v1/identity/users/", Method: "GET", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/preferences", Method: "GET", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/preferences", Method: "PUT", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/preferences", Method: "DELETE", RequiredScope: ""},
		// Delegation issuer (docs/adr/2026-07-23-delegated-agent-identity.md).
		// RequiredScope "" = any authenticated caller; the service layer
		// enforces the HUMAN/PAT mint constraint and revoke authorization.
		// GET /identity/delegation/run/{run_id} is intentionally absent — it is
		// XFCC-authenticated and registered with mux.Handle, never reaching the
		// scope middleware (same treatment as /identity/exchange).
		{PathPrefix: "/api/v1/identity/delegation", Method: "POST", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/delegation", Method: "GET", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/delegation", Method: "DELETE", RequiredScope: ""},
		// Account links (docs/adr/2026-12-01-integration-account-links-and-run-attribution.md).
		// A person reads and changes only their own links. The member list and
		// the counts read the tenant directory.
		{PathPrefix: "/api/v1/identity/integration-links", Method: "GET", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/integration-links", Method: "POST", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/integration-links", Method: "DELETE", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/integrations/", Method: "GET", RequiredScope: identity.UsersReadScope},
		{PathPrefix: "/api/v1/identity/integration-link-counts", Method: "GET", RequiredScope: identity.UsersReadScope},
	}
}

// initServer creates and configures the HTTP server with middleware and controllers.
func initServer(ctx context.Context, logger logging.Logger, db *storage.DB, redis *storage.RedisClient, metrics *platformmetrics.Bootstrap) (*http.Server, error) {
	apiServer := api.NewAPI(ctx, logger)

	controllers, err := initControllers(ctx, logger, db, redis)
	if err != nil {
		return nil, err
	}

	// Per-route, not in the global chain below: it must run after RoutePattern
	// has set the route on the request context. See Mux.HandleWithMiddleware.
	apiServer.SetMetricsMiddleware(metrics.Middleware())

	// Middleware order: Tracing (provides context) → Logging (uses trace context).
	server := apiServer.Server(
		ctx,
		ic.Current.Server.Port,
		ic.Current.Server.BasePath,
		mw.MiddlewareChain(
			mw.TracingMiddleware(),
			mw.LoggingMiddleware(logger),
			// Rewrites /run/{run_id}/… to /… with the run in context, so an agent's
			// call through the kora MCP carries its run (event spine ADR, section 7).
			mw.NewMiddleware(mw.StripRunPrefix),
		),
		controllers...,
	)

	return server, nil
}

// run starts the HTTP server and handles graceful shutdown.
// ctx is expected to be the signal-cancellable context created in main —
// cancellation drives shutdown of both the HTTP server and background
// goroutines (tenant registry watcher, etc.).
func run(ctx context.Context, logger logging.Logger, server *http.Server, metrics *platformmetrics.Bootstrap) {
	go func() {
		logger.Info(ctx, "Starting HTTP server", logging.Field{Key: "addr", Value: server.Addr})
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error(ctx, "Failed to start server", logging.Field{Key: "error", Value: err.Error()})
		}
	}()
	metrics.Start(ctx, logger)

	// Block until the context is canceled (SIGTERM / SIGINT from
	// signal.NotifyContext in main).
	<-ctx.Done()
	logger.Info(ctx, "Shutting down identity service...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), ic.Current.ShutdownTimeout())
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error(ctx, "Server forced to shutdown", logging.Field{Key: "error", Value: err.Error()})
	}
	metrics.StopServer(shutdownCtx, logger)

	logger.Info(ctx, "Identity service shutdown complete")
}
