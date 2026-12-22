package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	oc "github.com/runkora/kora/backend/cmd/operator/config"
	"github.com/runkora/kora/backend/internal/operator"
	"github.com/runkora/kora/backend/internal/operator/preflight"
	"github.com/runkora/kora/backend/internal/operator/webhookcert"
	"github.com/runkora/kora/backend/internal/platform/brand"
	"github.com/runkora/kora/backend/internal/platform/clients/declared"
	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/config"
	ip "github.com/runkora/kora/backend/internal/platform/inferenceproviders/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/ports"
)

const (
	webhookServiceName = "kora-operator-webhook"
	spiffeSocket       = "unix:///run/secrets/workload-spiffe-uds/socket"
)

func main() {
	ctx := context.Background()

	logger := initLogger()
	shutdownObservability, err := initObservability(ctx, logger)
	if err != nil {
		log.Fatalf("failed to setup observability: %v", err)
	}
	defer shutdownObservability()

	platformMCP := make([]operator.PlatformMCPServer, 0, len(oc.Current.Install.PlatformMCPServers))
	for _, p := range oc.Current.Install.PlatformMCPServers {
		platformMCP = append(platformMCP, operator.PlatformMCPServer(p))
	}
	operator.Apply(operator.Settings{
		Standalone:         oc.Current.Install.Standalone,
		SystemNamespace:    oc.Current.Install.SystemNamespace,
		IstioNamespace:     oc.Current.Install.IstioNamespace,
		TrustDomain:        oc.Current.Install.TrustDomain,
		PlatformMCPServers: platformMCP,
	})

	restCfg, err := buildRestConfig(ctx, logger)
	if err != nil {
		logger.Error(ctx, "failed to build Kubernetes REST config", logging.Field{Key: "error", Value: err.Error()})
		shutdownObservability()
		os.Exit(1) //nolint:gocritic // exitAfterDefer: explicit cleanup before exit
	}

	// `operator preflight` runs the prerequisite checks once and exits non-zero on
	// failure; the chart's helm test uses it.
	if len(os.Args) > 1 && os.Args[1] == "preflight" {
		code := runPreflightOnce(ctx, restCfg, logger)
		shutdownObservability()
		os.Exit(code)
	}

	logger.Info(ctx, "kora-operator starting",
		logging.Field{Key: "version", Value: oc.Current.App.Version},
		logging.Field{Key: "environment", Value: config.Environment()},
		logging.Field{Key: "systemNamespace", Value: oc.Current.Install.SystemNamespace},
	)

	if err := run(ctx, restCfg, logger); err != nil {
		logger.Error(ctx, "kora-operator exited with error", logging.Field{Key: "error", Value: err.Error()})
		shutdownObservability()
		os.Exit(1)
	}
	logger.Info(ctx, "kora-operator shutdown complete")
}

func run(ctx context.Context, restCfg *rest.Config, logger logging.Logger) error {
	install := oc.Current.Install

	// The product name goes into the SandboxImage descriptions agents list.
	b, err := brand.Load()
	if err != nil {
		return fmt.Errorf("load brand: %w", err)
	}

	// controller-runtime logs Reconcile errors and webhook TLS failures itself;
	// route them through the injected logger instead of discarding them.
	ctrl.SetLogger(logr.New(logging.NewLogrSink(logger)))

	mgr, err := initManager(restCfg)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}

	// Use a direct client before the manager cache starts.
	direct, err := client.New(restCfg, client.Options{Scheme: mgr.GetScheme()})
	if err != nil {
		return fmt.Errorf("create bootstrap client: %w", err)
	}
	certs := &webhookcert.Manager{
		Client:      direct,
		Logger:      logger,
		Namespace:   install.SystemNamespace,
		ServiceName: webhookServiceName,
		CertDir:     oc.Current.Operator.WebhookCertDir,
		External:    install.WebhookCertManager,
	}
	if err := certs.Bootstrap(ctx); err != nil {
		return fmt.Errorf("bootstrap webhook certificate: %w", err)
	}
	if err := mgr.Add(&webhookcert.Refresher{Manager: certs, Interval: 5 * time.Minute}); err != nil {
		return err
	}
	if err := mgr.Add(&webhookcert.Rotator{Manager: certs, Interval: time.Hour}); err != nil {
		return err
	}
	if err := (&webhookcert.DriftReconciler{Manager: certs}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("register webhook drift reconciler: %w", err)
	}

	checks := &preflight.Runner{Client: mgr.GetAPIReader(), Logger: logger, Config: preflightConfig()}
	if err := mgr.Add(&preflight.Loop{Runner: checks, Interval: install.Preflight.Interval()}); err != nil {
		return err
	}

	if err := initControllers(mgr, logger, checks, b); err != nil {
		return fmt.Errorf("register controllers: %w", err)
	}
	if err := initWebhooks(mgr); err != nil {
		return err
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	// Readiness depends only on the process. The preflight gates tenants, not
	// the webhooks; a transient prerequisite failure never blocks admission.
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}

	logger.Info(ctx, "starting controller-runtime manager")
	return mgr.Start(ctrl.SetupSignalHandler())
}

func runPreflightOnce(ctx context.Context, restCfg *rest.Config, logger logging.Logger) int {
	direct, err := client.New(restCfg, client.Options{Scheme: operator.NewScheme()})
	if err != nil {
		logger.Error(ctx, "create client", logging.Field{Key: "error", Value: err.Error()})
		return 1
	}
	res := (&preflight.Runner{Client: direct, Logger: logger, Config: preflightConfig()}).Run(ctx)
	for _, c := range res.Checks {
		state := "ok  "
		if !c.OK {
			state = "FAIL"
		}
		fmt.Printf("%s %-28s %s\n", state, c.Name, c.Message)
	}
	if res.OK() {
		return 0
	}
	return 1
}

func preflightConfig() preflight.Config {
	install := oc.Current.Install
	return preflight.Config{
		Standalone: install.Standalone, CaptureNamespace: install.CaptureNamespace,
		TrustDomain:          install.TrustDomain,
		SystemNamespace:      install.SystemNamespace,
		IstioNamespace:       install.IstioNamespace,
		IstioRevision:        install.IstioRevision,
		SPIREClassName:       install.SPIREClassName,
		SupportedIstioMinors: install.Preflight.SupportedIstioMinors,
		SPIFFESocket:         spiffeSocket,
		WebhookNames:         []string{webhookcert.Webhooks.Mutating, webhookcert.Webhooks.Validating},
	}
}

// initObservability sets up OTEL tracing and returns a cleanup function.
func initObservability(ctx context.Context, logger logging.Logger) (func(), error) {
	shutdown, _, err := observability.Setup(ctx, observability.Config{
		ServiceName:     oc.Current.Observability.ServiceName,
		ServiceVersion:  oc.Current.App.Version,
		Environment:     config.Environment(),
		ShutdownTimeout: oc.Current.ShutdownTimeout(),
		Logger:          logger,
	})
	if err != nil {
		return nil, err
	}
	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), oc.Current.ShutdownTimeout())
		defer cancel()
		if err := shutdown(shutdownCtx); err != nil {
			log.Printf("error shutting down observability: %v", err)
		}
	}, nil
}

func initLogger() logging.Logger {
	if observability.DefaultConfig.LogFormat == "console" {
		return logging.NewDevelopmentLogger()
	}
	return logging.NewLogger()
}

// buildRestConfig uses the in-cluster config when running as a pod and falls
// back to KUBECONFIG for local development.
func buildRestConfig(ctx context.Context, logger logging.Logger) (*rest.Config, error) {
	cfg, err := rest.InClusterConfig()
	if err == nil {
		logger.Info(ctx, "using in-cluster Kubernetes config")
		return cfg, nil
	}
	kubeconfig := clientcmd.NewDefaultClientConfigLoadingRules().GetLoadingPrecedence()
	logger.Info(ctx, "using kubeconfig", logging.Field{Key: "paths", Value: kubeconfig})
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{},
	).ClientConfig()
}

func initManager(restCfg *rest.Config) (ctrl.Manager, error) {
	syncPeriod := oc.Current.SyncPeriod()
	install := oc.Current.Install

	opts := ctrl.Options{
		Scheme: operator.NewScheme(),
		Cache: cache.Options{
			SyncPeriod: &syncPeriod,
			// The operator's Role covers InferenceProviders and ServiceEntries in the system namespace only.
			ByObject: map[client.Object]cache.ByObject{
				&ip.InferenceProvider{}: {Namespaces: map[string]cache.Config{install.SystemNamespace: {}}},
				// The operator caches only the sandbox image warmer DaemonSets.
				&appsv1.DaemonSet{}: {Label: operator.WarmerSelector()},
				// The operator caches only the Secrets a TriggerSource may reference.
				&corev1.Secret{}: {Label: operator.TriggerSourceSecretSelector()},
			},
		},
		// Bypass the cache to avoid a cluster-wide Secret informer.
		Client: client.Options{
			Cache: &client.CacheOptions{
				DisableFor: []client.Object{&corev1.Secret{}, &corev1.ConfigMap{}, &corev1.ServiceAccount{}},
			},
		},
		LeaderElection:          oc.Current.Operator.LeaderElection,
		LeaderElectionNamespace: install.SystemNamespace,
		LeaderElectionID:        "kora-operator-leader",
		HealthProbeBindAddress:  ":8081",
		WebhookServer: webhook.NewServer(webhook.Options{
			Port:    9443,
			CertDir: oc.Current.Operator.WebhookCertDir,
		}),
	}

	if install.Standalone {
		opts.Metrics.BindAddress = ":" + strconv.Itoa(ports.StandaloneOperatorMetrics)
	} else {
		opts.Cache.ByObject[operator.NewServiceEntry()] = cache.ByObject{Namespaces: map[string]cache.Config{install.SystemNamespace: {}}}
	}
	return ctrl.NewManager(restCfg, opts)
}

func initWebhooks(mgr ctrl.Manager) error {
	install := oc.Current.Install
	var sidecars *operator.StandaloneInjection
	if install.Standalone {
		var err error
		sidecars, err = operator.ParseStandaloneInjection(install.StandaloneInjection)
		if err != nil {
			return fmt.Errorf("load standalone injection: %w", err)
		}
	}
	injection := operator.InjectionConfig{
		Standalone:              sidecars,
		SystemNamespace:         install.SystemNamespace,
		ImagePullSecrets:        install.ImagePullSecrets,
		OTLPEndpoint:            observability.TenantOTLPEndpoint(),
		OTLPProtocol:            observability.TenantOTLPProtocol(),
		SamplingRate:            observability.SamplingRateString(),
		IdentityProxyImage:      install.Injection.IdentityProxyImage,
		IdentityProxyPullPolicy: corev1.PullPolicy(install.Injection.IdentityProxyPullPolicy),
		IdentityProxyResources:  install.Injection.IdentityProxyResources,
		OPAImage:                install.Injection.OPAImage,
		OPAPullPolicy:           corev1.PullPolicy(install.Injection.OPAPullPolicy),
		OPALogLevel:             install.Injection.OPALogLevel,
		OPAResources:            install.Injection.OPAResources,
		StartupProbeSeconds:     install.Injection.StartupProbeSeconds,
		SandboxSidecars: operator.SandboxSidecars{
			IstioProxy:    install.Injection.SandboxSidecars.IstioProxy,
			IdentityProxy: install.Injection.SandboxSidecars.IdentityProxy,
			OPA:           install.Injection.SandboxSidecars.OPA,
		}}
	decoder := admission.NewDecoder(mgr.GetScheme())
	mgr.GetWebhookServer().Register("/mutate-pod", &webhook.Admission{
		Handler: &operator.PodMutator{
			Client:  mgr.GetClient(),
			Decoder: decoder,
			Config:  injection,
		},
	})
	mgr.GetWebhookServer().Register("/validate-pod", &webhook.Admission{
		Handler: &operator.PodValidator{
			Config:        injection,
			Client:        mgr.GetClient(),
			Decoder:       decoder,
			IstioRevision: install.IstioRevision,
		},
	})
	mgr.GetWebhookServer().Register("/validate-connection", &webhook.Admission{
		Handler: &operator.ConnectionValidator{
			Client:  mgr.GetClient(),
			Decoder: decoder,
		},
	})
	return nil
}

func initControllers(mgr ctrl.Manager, logger logging.Logger, checks *preflight.Runner, b brand.Brand) error {
	install := oc.Current.Install

	registry := operator.NewTenantRegistry(mgr.GetClient(), logger)
	aggregator := operator.NewClientSecretAggregator(mgr.GetClient(), logger)
	caAggregator := operator.NewTenantCAAggregator(mgr.GetClient(), logger)
	connAggregator := operator.NewConnectionAggregator(mgr.GetClient(), logger)
	mcpAggregator := operator.NewMCPServerAggregator(mgr.GetClient(), logger)
	oauthAggregator := operator.NewOAuthClientAggregator(mgr.GetClient(), logger)
	marketplaceAggregator := operator.NewSkillMarketplaceAggregator(mgr.GetClient(), logger)

	tenantReconciler := &operator.TenantReconciler{
		Client:                mgr.GetClient(),
		Scheme:                mgr.GetScheme(),
		Registry:              registry,
		Aggregator:            aggregator,
		CAAggregator:          caAggregator,
		ConnAggregator:        connAggregator,
		MCPAggregator:         mcpAggregator,
		OAuthAggregator:       oauthAggregator,
		MarketplaceAggregator: marketplaceAggregator,
		Logger:                logger,
		BundlePollingMinDelay: install.Injection.BundlePollingMinDelay,
		BundlePollingMaxDelay: install.Injection.BundlePollingMaxDelay,
		IstioRevision:         install.IstioRevision,
		PodSecurity: operator.PodSecurityLabels{
			Enforce: install.PodSecurity.Enforce,
			Warn:    install.PodSecurity.Warn,
			Audit:   install.PodSecurity.Audit,
		},
		ImagePullSecrets: install.ImagePullSecrets,
		SandboxBase:      operator.SandboxBase{Image: install.SandboxImages.BaseImage, Warm: install.SandboxImages.WarmBase},
		SandboxBundled:   bundledSandboxImages(install.SandboxImages.Bundled),
		ProductName:      b.ProductName(),
		Collector:        agentCollector(install.CollectorNamespace, install.CollectorCIDRs),
		Preflight:        preflightSource{checks},
	}
	if err := tenantReconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	// Identity reads the tenant registry at startup and fails without it: seed
	// it before the first tenant exists.
	if err := mgr.Add(manager.RunnableFunc(registry.Sync)); err != nil {
		return fmt.Errorf("add tenant registry seed: %w", err)
	}

	if err := initProviderAndSandboxControllers(mgr, logger); err != nil {
		return err
	}

	mcpServerReconciler := &operator.MCPServerReconciler{
		Client:     mgr.GetClient(),
		Scheme:     mgr.GetScheme(),
		PodReader:  mgr.GetAPIReader(),
		Aggregator: mcpAggregator,
		Logger:     logger,
	}
	if err := mcpServerReconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	// Aggregate once at start: an install with no tenant and no MCPServer has no
	// reconcile, and the platform MCP servers would keep the replica a new
	// install gives them. A failure is logged: the next reconcile aggregates again.
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		if !mgr.GetCache().WaitForCacheSync(ctx) {
			return nil
		}
		if err := mcpAggregator.Sync(ctx); err != nil {
			logger.Warn(ctx, "MCP server registry seed failed", logging.Field{Key: "error", Value: err.Error()})
		}
		return nil
	})); err != nil {
		return fmt.Errorf("add MCP server registry seed: %w", err)
	}

	marketplaceReconciler := &operator.SkillMarketplaceReconciler{
		Client:     mgr.GetClient(),
		Aggregator: marketplaceAggregator,
		Logger:     logger,
	}
	if err := marketplaceReconciler.SetupWithManager(mgr); err != nil {
		return err
	}

	integrationAggregator := operator.NewIntegrationAggregator(mgr.GetClient(), logger)
	if identityURL := oc.Current.Declared.IdentityURL; identityURL != "" {
		identity := identityclient.NewClient(identityURL, logger)
		token := identity.SelfTokenSource()
		integrationAggregator.SweepLinks = func(ctx context.Context, tenantID string, keep []identityclient.IntegrationRef) error {
			bearer, err := token(ctx)
			if err != nil {
				return err
			}
			return identity.SweepIntegrationLinks(ctx, bearer, tenantID, keep)
		}
	}
	integrationReconciler := &operator.IntegrationReconciler{
		Client:   mgr.GetClient(),
		Scheme:   mgr.GetScheme(),
		Registry: integrationAggregator,
		Logger:   logger,

		AllowInNamespaceProviderEndpoints: install.AllowInNamespaceProviderEndpoints,
	}
	if err := integrationReconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	// Render once at start: an Integration deleted while the operator was down leaves no event.
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		if !mgr.GetCache().WaitForCacheSync(ctx) {
			return nil
		}
		return integrationAggregator.Sync(ctx, nil)
	})); err != nil {
		return fmt.Errorf("add integration registry seed: %w", err)
	}
	return initDeclared(mgr, logger)
}

// initDeclared registers the controllers that project declarative resources
// into their owning services, and the sweep that deletes items whose resource
// is gone. Every call carries the operator's own platform token.
func initDeclared(mgr ctrl.Manager, logger logging.Logger) error {
	cfg := oc.Current.Declared
	if cfg.IdentityURL == "" {
		logger.Info(context.Background(), "declared resource projection is off: declared.identityURL is not set")
		return nil
	}
	token := identityclient.NewClient(cfg.IdentityURL, logger).SelfTokenSource()
	reconcilers := operator.NewDeclaredReconcilers(mgr.GetClient(), mgr.GetAPIReader(), declaredClients(cfg, token, logger), logger)
	for _, r := range reconcilers {
		if err := r.SetupWithManager(mgr); err != nil {
			return err
		}
	}
	return mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		if !mgr.GetCache().WaitForCacheSync(ctx) {
			return nil
		}
		return operator.SweepAll(ctx, reconcilers, oc.Current.SyncPeriod(), logger)
	}))
}

// declaredClients builds one client per owning service, all sharing token.
func declaredClients(cfg oc.Declared, token declared.TokenSource, logger logging.Logger) operator.DeclaredClients {
	return operator.DeclaredClients{
		Agents:           declared.NewClient(cfg.AgentsURL, token, logger),
		Triggers:         declared.NewClient(cfg.TriggersURL, token, logger),
		PolicyService:    declared.NewClient(cfg.PolicyServiceURL, token, logger),
		InferenceGateway: declared.NewClient(cfg.InferenceGatewayURL, token, logger),
		SkillsService:    declared.NewClient(cfg.SkillsServiceURL, token, logger),
	}
}

// preflightSource adapts the runner to the reconciler's narrow interface.
type preflightSource struct{ runner *preflight.Runner }

func (p preflightSource) Latest() (operator.PreflightResult, bool) {
	res, ok := p.runner.Latest()
	if !ok {
		return operator.PreflightResult{}, false
	}
	return operator.PreflightResult{OK: res.OK(), Failures: res.Failures()}, true
}

// agentCollector is the collector agent pods may export to, from the tenant
// collector endpoint: in the cluster when a namespace is set, otherwise at the
// external CIDRs. The port defaults to 4317, as the chart's collector rule does.
func agentCollector(namespace string, cidrs []string) operator.AgentCollector {
	authority := observability.CollectorAuthority()
	if authority == "" {
		return operator.AgentCollector{}
	}
	host, port := authority, 4317
	if h, p, err := net.SplitHostPort(authority); err == nil {
		host = h
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	return operator.AgentCollector{Namespace: namespace, Host: host, Port: port, CIDRs: cidrs}
}

// bundledSandboxImages converts the rendered bundled image settings for the tenant reconciler.
func bundledSandboxImages(in map[string]oc.BundledSandboxImage) map[string]operator.BundledSandboxImage {
	out := make(map[string]operator.BundledSandboxImage, len(in))
	for key, img := range in {
		out[key] = operator.BundledSandboxImage{Image: img.Image, Enabled: img.Enabled, Warm: img.Warm}
	}
	return out
}

func initProviderAndSandboxControllers(mgr ctrl.Manager, logger logging.Logger) error {
	install := oc.Current.Install
	if !install.Standalone {
		providerReconciler := &operator.InferenceProviderReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme()}
		if err := providerReconciler.SetupWithManager(mgr); err != nil {
			return err
		}
	}
	sandboxImageReconciler := &operator.SandboxImageReconciler{
		Client:      mgr.GetClient(),
		Scheme:      mgr.GetScheme(),
		Registry:    operator.NewRemoteRegistry(install.SandboxImages.RegistryMirrors),
		Logger:      logger,
		PullSecrets: install.ImagePullSecrets,
		Placement:   operator.WarmerPlacement(install.SandboxImages.WarmerPlacement),
		Sidecars: operator.WarmerSidecars{
			IdentityProxy: install.Injection.IdentityProxyImage,
			OPA:           install.Injection.OPAImage,
			Istio: func(ctx context.Context) (preflight.ProxyImage, error) {
				if install.Standalone {
					return preflight.ProxyImage{Ref: install.EnvoyImage, PullSecrets: install.ImagePullSecrets}, nil
				}
				return preflight.IstioProxyImage(ctx, mgr.GetClient(), install.IstioNamespace, install.IstioRevision)
			},
		},
		Resync: oc.Current.SyncPeriod(),
	}
	if err := sandboxImageReconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	return nil
}
