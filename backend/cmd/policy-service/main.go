package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/sdk/resource"

	psc "github.com/runkora/kora/backend/cmd/policy-service/config"
	platformapi "github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/config"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/storage"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policygw"
	"github.com/runkora/kora/backend/internal/policyservice/api"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/principalroles"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

func main() {
	if err := realMain(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func realMain() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := psc.Current.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	logger := initLogger()
	shutdownObservability, res, err := initObservability(ctx, logger)
	if err != nil {
		return fmt.Errorf("setup observability: %w", err)
	}
	defer shutdownObservability()

	logger.Info(ctx, "Policy service starting", logging.Field{Key: "version", Value: psc.Current.App.Version})

	metrics, err := platformmetrics.Setup(ctx, psc.Current.Metrics, res, psc.Current.Observability.ServiceName, logger)
	if err != nil {
		return fmt.Errorf("setup metrics: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), psc.Current.Metrics.ShutdownTimeout())
		defer cancel()
		metrics.Shutdown(shutdownCtx, logger)
	}()

	storageCfg, err := storage.LoadStorageConfig()
	if err != nil {
		return fmt.Errorf("load storage config: %w", err)
	}

	db, err := storage.New(ctx, &storageCfg.Postgres, logger)
	if err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	defer db.Close()

	pool := storage.NewPool(db.Pool())
	grantRepo := grants.NewPostgresRepository(pool)
	vocabRepo := vocabulary.NewPostgresRepository(db.Pool())
	roleRepo := roles.NewPostgresRepository(pool)
	tenantBudgetRepo := tenantbudget.NewPostgresRepository(pool)
	principalRolesRepo := principalroles.NewPostgresRepository(db.Pool())
	routeStore := routes.NewStore()
	routeRepo := routes.NewPostgresRepository(pool)

	bundleCfg := bundle.Config{
		JWKSURL:            psc.Current.Bundle.JWKSURL,
		Issuer:             psc.Current.Bundle.Issuer,
		Audience:           psc.Current.Bundle.Audience,
		FrontendHost:       psc.Current.Bundle.FrontendHost,
		TelemetryCollector: observability.CollectorAuthority(),
	}
	compiler := bundle.NewCompiler(bundleCfg, routeStore)
	tenantRegistry := declarative.NewRegistry(psc.Current.Bundle.TenantsPath)
	bundleSrv := bundle.NewServer(compiler, grantRepo, vocabRepo, roleRepo, tenantBudgetRepo, principalRolesRepo, routeRepo, tenantRegistry,
		bundle.Timing{Interval: psc.Current.RebuildInterval(), Timeout: psc.Current.RebuildTimeout(), FailClosedAfter: psc.Current.FailClosedAfter()}, logger)

	// The shared revoked-JTI blocklist refuses a revoked delegation before its
	// token expires (docs/adr/2026-07-23-delegated-agent-identity.md).
	redis, err := storage.NewRedis(ctx, &storageCfg.Redis, logger)
	if err != nil {
		return fmt.Errorf("initialize redis: %w", err)
	}
	defer func() { _ = redis.Close() }()

	verifier := token.NewVerifierFromConfig(ctx, token.LoadConfig())
	svc := api.NewService(grantRepo, vocabRepo, roleRepo, tenantBudgetRepo, bundleSrv, routeStore, routeRepo, logger)
	svc.SetTenantLimits(tenantRegistry)

	// Build every bundle before serving so an enforcement point's first poll
	// finds one. The loop then rebuilds on a timer and on each write's kick.
	if err := bundleSrv.Rebuild(ctx); err != nil {
		logger.Error(ctx, "startup bundle rebuild failed", logging.Field{Key: "error", Value: err.Error()})
	}
	go bundleSrv.Run(ctx)

	// Self-register the policy service's own routes and platform scope
	// vocabulary, and keep re-registering.
	//
	// The call is in-process and needs no token. KeepRegistered retries it
	// until the first success, so a database blip at boot does not leave the
	// platform:* vocabulary unpublished.
	go routescopes.KeepRegistered(ctx, logger, "policy-service",
		func(ctx context.Context) error {
			return svc.RegisterRoutes(ctx, "policy-service", "", selfRegisteredRoutes(), selfRegisteredScopes())
		})

	// In-process policy evaluator for scope enforcement. The bundle endpoint is
	// served by this same process; the evaluator polls it via loopback HTTP.
	// Slightly wasteful but keeps ScopeEnforcementMiddleware (docs/adr/2026-06-04-platform-scope-enforcement-middleware.md) uniform
	// across services with no special-cased in-process bundle wiring.
	bundleEndpoint := fmt.Sprintf("http://localhost:%d/api/v1/policy/bundles", psc.Current.Server.Port)
	policyEval := policy.NewEvaluator(bundleEndpoint, 30*time.Second, logger)
	policyEval.Start(ctx)

	// Declared tenant budgets follow the tenant registry (docs/adr/2026-10-24-declarative-resources.md).
	go svc.RunTenantBudgets(ctx, tenantRegistry)

	controller := api.NewController(svc, logger, verifier, storage.NewJTIBlocklist(redis), policyEval, policyServiceRoutes(), psc.Current.Server.BasePath, tenantRegistry)
	// The operator applies PolicyRole resources through /api/v1/internal/declared/policyroles.
	declaredController := declarative.NewController(verifier, logger, map[string]declarative.Applier{
		declarative.KindPolicyRoles: api.NewRoleApplier(svc),
	}).WithEvents(pool)
	// kora-agents reads the role count into the tenant's usage status
	// (docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 10).
	usageController := limits.NewUsageController(limits.Roles, svc.CountRoles, mw.AuthMiddleware(verifier, logger), logger)
	server := initServer(ctx, logger, metrics, psc.Current.Server.Port, psc.Current.Server.BasePath, controller, declaredController, usageController, readiness{logger: logger, published: compiler.GatewayReady})

	// The in-app authorization API (check, query, scopes, explain, simulate)
	// listens on its own port, so a network policy can admit tenant and sandbox
	// pods to the policy API port without admitting them here
	// (docs/adr/2026-12-09-merge-policy-gateway-into-policy-service.md). It
	// shares the evaluator, token verifier and JTI blocklist with the API above.
	gatewayServer := initGatewayServer(ctx, logger, metrics, psc.Current.Server.GatewayPort, psc.Current.Server.GatewayBasePath, policyEval, verifier, storage.NewJTIBlocklist(redis))

	return run(ctx, logger, metrics, server, gatewayServer)
}

// selfRegisteredRoutes returns the route → scope bindings the policy service
// publishes for itself into the route registration table, from which they are compiled
// into every tenant bundle for Layer 1 Envoy/OPA enforcement.
func selfRegisteredRoutes() []routes.RouteScope {
	return []routes.RouteScope{
		{PathPrefix: "/api/v1/policy/stats", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/grants", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/grants", Method: "POST", RequiredScope: "platform:grants:write"},
		{PathPrefix: "/api/v1/policy/grants", Method: "PATCH", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/grants", Method: "DELETE", RequiredScope: "platform:grants:write"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "GET", RequiredScope: "platform:budgets:read"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "PUT", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "DELETE", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/vocabulary", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/roles", Method: "GET", RequiredScope: "platform:roles:read"},
		{PathPrefix: "/api/v1/policy/roles", Method: "PUT", RequiredScope: "platform:roles:write"},
		{PathPrefix: "/api/v1/policy/roles", Method: "PATCH", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/roles", Method: "DELETE", RequiredScope: "platform:roles:write"},
	}
}

// selfRegisteredScopes returns the platform scope vocabulary the policy service
// owns. Upserted into the vocabulary table on every registration so grants and
// roles can reference these scopes.
func selfRegisteredScopes() []routes.ScopeDeclaration {
	return []routes.ScopeDeclaration{
		{Scope: "platform:grants:read", ResourceType: "platform", PathSegments: []string{"grants"}, Action: "read", Description: "Read policy grants and vocabulary"},
		{Scope: "platform:grants:write", ResourceType: "platform", PathSegments: []string{"grants"}, Action: "write", Description: "Create and delete policy grants"},
		{Scope: "platform:roles:read", ResourceType: "platform", PathSegments: []string{"roles"}, Action: "read", Description: "Read role→scope mappings"},
		{Scope: "platform:roles:write", ResourceType: "platform", PathSegments: []string{"roles"}, Action: "write", Description: "Create and delete role→scope mappings"},
		{Scope: "platform:budgets:read", ResourceType: "platform", PathSegments: []string{"budgets"}, Action: "read", Description: "Read tenant budget assignments"},
		{Scope: "platform:budgets:write", ResourceType: "platform", PathSegments: []string{"budgets"}, Action: "write", Description: "Manage tenant budget assignments on roles and grants"},
	}
}

// policyServiceRoutes returns the route → required-scope table consumed by
// ScopeEnforcementMiddleware (docs/adr/2026-06-04-platform-scope-enforcement-middleware.md). Mirrors the table self-registered
// with the policy-service routestore above, plus entries for routes the
// service hosts but does not currently register (effective-scopes, routes,
// stats, vocabulary GETs). The /policy/bundles/ prefix is bypassed inside
// Controller.Middleware() and so is intentionally omitted.
//
// Entries marked RequiredScope: "" require authentication only and pass
// through after AuthMiddleware. Entries with a non-empty scope go through
// policy.Evaluator.Check against the principal's grants.
func policyServiceRoutes() []routescopes.RouteScope {
	return []routescopes.RouteScope{
		{PathPrefix: "/api/v1/policy/stats", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/grants", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/grants", Method: "POST", RequiredScope: "platform:grants:write"},
		{PathPrefix: "/api/v1/policy/grants", Method: "PATCH", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/grants", Method: "DELETE", RequiredScope: "platform:grants:write"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "GET", RequiredScope: "platform:budgets:read"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "PUT", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/tenant-budget", Method: "DELETE", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/vocabulary", Method: "GET", RequiredScope: "platform:grants:read"},
		{PathPrefix: "/api/v1/policy/roles", Method: "GET", RequiredScope: "platform:roles:read"},
		{PathPrefix: "/api/v1/policy/roles", Method: "PUT", RequiredScope: "platform:roles:write"},
		{PathPrefix: "/api/v1/policy/roles", Method: "PATCH", RequiredScope: "platform:budgets:write"},
		{PathPrefix: "/api/v1/policy/roles", Method: "DELETE", RequiredScope: "platform:roles:write"},
		// /effective-scopes returns the caller's own effective scopes — open to
		// any authenticated principal so they can inspect what they hold.
		{PathPrefix: "/api/v1/policy/effective-scopes", Method: "GET", RequiredScope: ""},
		// /routes is the route registry — readable by anyone authenticated.
		{PathPrefix: "/api/v1/policy/routes", Method: "GET", RequiredScope: ""},
		// /routes/register is called by other platform services at startup with
		// a SYSTEM/SERVICE SPIFFE-derived token; gated by platform:routes:write
		// in the future. The handler limits each caller to its own service, and
		// Istio AuthorizationPolicy restricts this path to in-mesh callers.
		{PathPrefix: "/api/v1/policy/routes/register", Method: "POST", RequiredScope: ""},
	}
}

func initObservability(ctx context.Context, logger logging.Logger) (func(), *resource.Resource, error) {
	shutdown, res, err := observability.Setup(ctx, observability.Config{
		ServiceName:     psc.Current.Observability.ServiceName,
		ServiceVersion:  psc.Current.App.Version,
		Environment:     config.Environment(),
		ShutdownTimeout: psc.Current.ShutdownTimeout(),
		Logger:          logger,
	})
	if err != nil {
		return nil, nil, err
	}
	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), psc.Current.ShutdownTimeout())
		defer cancel()
		if err := shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "Error shutting down observability: %v\n", err)
		}
	}, res, nil
}

func initLogger() logging.Logger {
	if observability.DefaultConfig.LogFormat == "console" {
		return logging.NewDevelopmentLogger()
	}
	return logging.NewLogger()
}

// initGatewayServer builds the server for the in-app authorization API: the
// check, query and scopes routes, backed by the shared evaluator.
func initGatewayServer(ctx context.Context, logger logging.Logger, metrics *platformmetrics.Bootstrap, port int, basePath string, eval policy.Evaluator, verifier *token.Verifier, blocklist mw.JTIBlocklist) *http.Server {
	controller := policygw.NewController(policygw.NewService(eval, logger), verifier, blocklist, logger)
	return initServer(ctx, logger, metrics, port, basePath, controller)
}

func initServer(ctx context.Context, logger logging.Logger, metrics *platformmetrics.Bootstrap, port int, basePath string, controllers ...platformapi.Controller) *http.Server {
	apiServer := platformapi.NewAPI(ctx, logger)

	// Per-route, not in the global chain below: it must run after RoutePattern
	// has set the route on the request context. See Mux.HandleWithMiddleware.
	apiServer.SetMetricsMiddleware(metrics.Middleware())

	return apiServer.Server(
		ctx,
		port,
		basePath,
		mw.MiddlewareChain(
			mw.TracingMiddleware(notTimerPoll(basePath)),
			mw.LoggingMiddleware(logger),
			// Rewrites /run/{run_id}/… to /… with the run in context, so an agent's
			// call through the kora MCP carries its run (event spine ADR, section 7).
			mw.NewMiddleware(mw.StripRunPrefix),
		),
		controllers...,
	)
}

// notTimerPoll leaves OPA bundle polls and route scope re-registration untraced.
func notTimerPoll(basePath string) mw.TraceFilter {
	base := strings.TrimSuffix(basePath, "/")
	return func(r *http.Request) bool {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, base+"/policy/bundles/"):
			return false
		case r.Method == http.MethodPost && r.URL.Path == base+"/policy/routes/register":
			return false
		}
		return true
	}
}

// run serves every server until ctx is done, then shuts them down. A server
// that cannot bind or stops serving ends the process with an error, so a pod
// never stays Ready with one of its listeners down.
func run(ctx context.Context, logger logging.Logger, metrics *platformmetrics.Bootstrap, servers ...*http.Server) error {
	serveErr := make(chan error, len(servers))
	for _, server := range servers {
		go func() {
			logger.Info(ctx, "Starting HTTP server", logging.Field{Key: "addr", Value: server.Addr})
			if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				logger.Error(ctx, "Failed to start server", logging.Field{Key: "addr", Value: server.Addr}, logging.Field{Key: "error", Value: err.Error()})
				serveErr <- fmt.Errorf("serve %s: %w", server.Addr, err)
			}
		}()
	}
	metrics.Start(ctx, logger)

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-serveErr:
	}
	logger.Info(ctx, "Shutting down policy service...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), psc.Current.ShutdownTimeout())
	defer cancel()

	for _, server := range servers {
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error(ctx, "Server forced to shutdown", logging.Field{Key: "addr", Value: server.Addr}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
	metrics.StopServer(shutdownCtx, logger)

	logger.Info(ctx, "Policy service shutdown complete")
	return runErr
}
