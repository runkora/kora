// Package agentsConfig holds configuration for the kora-agents binary.
package agentsConfig

import (
	"errors"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/runkora/kora/backend/internal/agents/sandbox/landlockmode"
	"github.com/runkora/kora/backend/internal/platform/config"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
)

// Config holds kora-agents configuration values.
//
// Values are loaded from:
//
//  1. cmd/kora-agents/config/base.yaml  — service defaults
//  2. cmd/kora-agents/config/{env}.yaml — env overrides (optional)
//  3. /etc/kora/config/cmd/kora-agents.yaml — rendered by the chart
type Config struct {
	App struct {
		Version string `yaml:"version"`
	} `yaml:"app"`

	Server struct {
		Port                int    `yaml:"port"`
		BasePath            string `yaml:"basePath"`
		ShutdownTimeoutSecs int    `yaml:"shutdownTimeoutSecs"`
	} `yaml:"server"`

	Observability struct {
		ServiceName string `yaml:"serviceName"`
	} `yaml:"observability"`

	Metrics platformmetrics.Config `yaml:"metrics"`

	Kubernetes struct {
		// InCluster uses the pod's service account token. Set false for local dev.
		InCluster bool `yaml:"inCluster"`
		// ClientQPS and ClientBurst rate-limit the Kubernetes client. Each run placement, scaler pass,
		// message, interrupt and terminate makes API calls, and client-go's defaults of 5 and 10 throttle a burst of runs.
		ClientQPS   float32 `yaml:"clientQPS"`
		ClientBurst int     `yaml:"clientBurst"`
		// TenantNamespacePrefix is prepended to tenant IDs to form namespace names.
		TenantNamespacePrefix string `yaml:"tenantNamespacePrefix"`
		// SystemNamespace is where kora-agents itself runs.
		SystemNamespace string `yaml:"systemNamespace"`
		// TenantsPath is where the chart mounts the kora-tenants registry.
		TenantsPath string `yaml:"tenantsPath"`
	} `yaml:"kubernetes"`

	Platform struct {
		// TrustDomain is the SPIFFE trust domain (e.g. "runkora.test").
		// Used to build agent SPIFFE IDs for policy grant creation.
		TrustDomain string `yaml:"trustDomain"`
		// IdentityServiceURL is the base URL of the kora-identity service.
		// Used by the policy client's token function to exchange the pod's SVID
		// for a platform bearer token.
		IdentityServiceURL string `yaml:"identityServiceURL"`
		// PolicyServiceURL is the base URL of the kora-policy-service.
		// When empty, grant management is skipped (local dev without policy service).
		PolicyServiceURL string `yaml:"policyServiceURL"`
		// InferenceGatewayURL is the base URL of the inference gateway, asked which
		// ceiling stopped a budget_exhausted run. When empty, the run_state event has no budget.
		InferenceGatewayURL string `yaml:"inferenceGatewayURL"`
		// EventsURL is the base URL of kora-events, whose internal stream carries
		// the run changes the run list stream serves.
		EventsURL string `yaml:"eventsURL"`
		// SkillsServiceURL is the base URL of skills-service, which lists a
		// tenant's skill bundles. When empty, bundle assignments are not checked.
		SkillsServiceURL string `yaml:"skillsServiceURL"`

		// TriggersURL is the base URL of kora-triggers, which counts the tenant's
		// triggers for the usage status.
		TriggersURL string `yaml:"triggersURL"`
	} `yaml:"platform"`

	Policy PolicyConfig `yaml:"policy"`

	Drafts DraftsConfig `yaml:"drafts"`

	Agents struct {
		// SessionManagerImage is the container image for session-manager pool pods.
		SessionManagerImage string `yaml:"sessionManagerImage"`
		// SandboxImage is the base image reference that rendered previews use.
		// Live sandboxes run the digest pinned on the kora-base SandboxImage.
		SandboxImage string `yaml:"sandboxImage"`
		// Environments bounds environment sizes. Default also sizes the
		// built-in default environment. Each dimension is a Kubernetes quantity.
		Environments struct {
			DefaultSize EnvironmentSize `yaml:"defaultSize"`
			MaxSize     EnvironmentSize `yaml:"maxSize"`
		} `yaml:"environments"`
		// SandboxGitAuthorName/Email set the git identity (GIT_AUTHOR_* and
		// GIT_COMMITTER_*) for commits the agent makes inside the sandbox. Set
		// per-deployment so the platform identity is not baked into the operator.
		SandboxGitAuthorName  string `yaml:"sandboxGitAuthorName"`
		SandboxGitAuthorEmail string `yaml:"sandboxGitAuthorEmail"`
		// ImagePullSecrets names the Secrets, present in every tenant namespace,
		// that session-manager and sandbox pods pull their images with.
		ImagePullSecrets []string `yaml:"imagePullSecrets"`
		// MaxConcurrentRuns is the default ceiling applied to new agent types.
		MaxConcurrentRuns int `yaml:"maxConcurrentRuns"`
		// Guardrails are the install's sandbox provisioning settings, sent with
		// every run (docs/adr/2026-09-29-agent-run-guardrails.md).
		Guardrails struct {
			SandboxProvisionAttempts    int `yaml:"sandboxProvisionAttempts"`
			SandboxProvisionBackoffSecs int `yaml:"sandboxProvisionBackoffSecs"`
			SandboxProvisionBudgetSecs  int `yaml:"sandboxProvisionBudgetSecs"`
		} `yaml:"guardrails"`
		// SandboxStartupSeconds is how long sandbox-exec may take to start before
		// its startup probe restarts it. Zero takes the default.
		SandboxStartupSeconds int `yaml:"sandboxStartupSeconds"`
		// IdleTimeout is how long a run may sit idle before its session closes,
		// by how the run started. Sent to the session-manager with each run.
		IdleTimeout struct {
			// ManualSecs applies to a run a person started, and to a trigger run once a person messages it.
			ManualSecs int `yaml:"manualSecs"`
			// TriggerSecs applies to a run a trigger started.
			TriggerSecs int `yaml:"triggerSecs"`
		} `yaml:"idleTimeout"`
		// SilenceTimeoutSecs is how long an active run may record no events before the
		// reaper fails it. Zero takes the service default (15 minutes).
		SilenceTimeoutSecs int `yaml:"silenceTimeoutSecs"`
		// Pool is each tenant's unbound session-manager pods (docs/adr/2026-11-22-agent-cold-tier.md).
		Pool struct {
			// Size is how many unbound pods each tenant keeps ready.
			Size int32 `yaml:"size"`
		} `yaml:"pool"`
		// Scheduling configures the run scheduler that starts pending runs
		// (docs/adr/2026-10-12-run-scheduling.md).
		Scheduling struct {
			// WorkerConcurrency is how many runs one replica starts at once.
			WorkerConcurrency int `yaml:"workerConcurrency"`
			// ScalerConcurrency is how many agents one replica's scaler checks at once.
			ScalerConcurrency int `yaml:"scalerConcurrency"`
			// PollIntervalSecs is how often the scheduler claims pending runs, and how long a released run waits.
			PollIntervalSecs int `yaml:"pollIntervalSecs"`
			// UnplacedChargeCap is the most strides above the virtual clock that a tenant can be left with by the
			// claims it could not place. A stride is the virtual time one claimed run costs the tenant, and virtual
			// time is the counter that orders tenants in the claim. The default is the larger of twice the worker
			// slots of all replicas and the p90 pod ready time in poll intervals, 33 with the chart defaults
			// (docs/adr/2026-12-07-weighted-fair-run-claiming.md, Decision 4).
			UnplacedChargeCap int `yaml:"unplacedChargeCap"`
			// StartBudgetSecs is how long a run may stay pending with no agent pod Ready or coming up before it fails.
			StartBudgetSecs int `yaml:"startBudgetSecs"`
			// ProvisionBudgetSecs is how long a run may wait for its agent to finish provisioning before it fails.
			ProvisionBudgetSecs int `yaml:"provisionBudgetSecs"`
			// MinReplicas is the floor of each agent's session-manager pods. The scaler adds pods above it as runs need them.
			MinReplicas int32 `yaml:"minReplicas"`
			// MaxReplicas is the ceiling of each agent's session-manager pods. The scaler never adds pods past it or the agent's total.
			MaxReplicas int32 `yaml:"maxReplicas"`
			// DrainGracePeriodSecs is how long a terminating session-manager pod waits for its runs to end.
			DrainGracePeriodSecs int64 `yaml:"drainGracePeriodSecs"`
			// PlacementWatermark is the fraction of a pod's memory.max below which it takes a run.
			PlacementWatermark float64 `yaml:"placementWatermark"`
			// PressureLimit is the fraction of memory.max at which the session-manager kills its newest run.
			PressureLimit float64 `yaml:"pressureLimit"`
			// StartingRunAllowance is the memory a starting run is assumed to take before the next reading, by harness.
			StartingRunAllowance StartingRunAllowance `yaml:"startingRunAllowance"`
			// StartingRunWindowSecs is how long after its pod assignment a live run still counts as starting.
			StartingRunWindowSecs int `yaml:"startingRunWindowSecs"`
			// WarmAfterSecs is how long an agent stays idle before its pods shrink to the warm requests. Zero turns the warm tier off.
			WarmAfterSecs int `yaml:"warmAfterSecs"`
			// ColdAfterSecs is how long an agent with no pending, starting, active or idle run keeps its pods before the
			// scaler deletes them. Zero keeps every agent at its floor of pods.
			ColdAfterSecs int `yaml:"coldAfterSecs"`
		} `yaml:"scheduling"`
		// ConnectionRegistryPath is the mounted connections.json file rendered by
		// the operator's ConnectionAggregator into the kora-tenant-connections
		// ConfigMap. kora-agents reads it to serve the read-only connection
		// catalog (GET /api/v1/connections). Absent/empty yields an empty catalog.
		ConnectionRegistryPath string `yaml:"connectionRegistryPath"`
		// IntegrationRegistryPath is the mounted integrations.json the operator
		// renders into the kora-integrations ConfigMap. An absent file yields no integrations.
		IntegrationRegistryPath string `yaml:"integrationRegistryPath"`
		// ManifestPatchDir is the directory of kustomize patch files applied to
		// the resources kora-agents provisions. The chart mounts the manifest
		// patches ConfigMap here. A missing directory means no patches.
		ManifestPatchDir string `yaml:"manifestPatchDir"`
		// WorkloadsFile is the mounted YAML the chart renders from
		// agents.workloads and agents.workspace: placement, pod metadata,
		// service account annotations and workspace storage for the resources
		// kora-agents provisions. A missing file means no customization.
		// See docs/adr/2026-09-16-first-class-workload-placement.md.
		WorkloadsFile string `yaml:"workloadsFile"`
		// SessionManager holds settings for the session-manager pods kora-agents provisions.
		SessionManager struct {
			// AuthorizationPolicyEnabled creates an Istio AuthorizationPolicy
			// for each agent's pods and each tenant pool restricting the
			// session-manager port to the kora-agents principal. Requires SPIFFE/mTLS, so the
			// chart sets it from platform.spiffe.enabled AND
			// agents.authorizationPolicy.enabled.
			AuthorizationPolicyEnabled bool `yaml:"authorizationPolicyEnabled"`
			// Landlock is enforce or bestEffort. enforce keeps agents off a node
			// whose kernel cannot confine them; the chart sets it from agents.landlock.
			Landlock string `yaml:"landlock"`
		} `yaml:"sessionManager"`
		// SandboxMount gives each sandbox a working folder on its local disk at
		// /workspaces/<run>/sandbox, mounted into the session-manager pod by the
		// sandbox-mount node agent (docs/adr/2026-10-08-sandbox-workspace-mount.md).
		SandboxMount bool `yaml:"sandboxMount"`
		// Grading configures the grading worker (docs/adr/2026-11-19-graders.md).
		Grading struct {
			// WindowTokens is the decision model's input window that a run's state is fitted to.
			WindowTokens int `yaml:"windowTokens"`
			// Concurrency is how many grade jobs one replica grades at once.
			Concurrency int `yaml:"concurrency"`
			// PollIntervalSecs is how often the worker claims due grade jobs.
			PollIntervalSecs int `yaml:"pollIntervalSecs"`
		} `yaml:"grading"`
	} `yaml:"agents"`
}

// StartingRunAllowance holds one memory allowance per harness, keyed as the chart's agents.scheduling.startingRunAllowance.
type StartingRunAllowance struct {
	ClaudeCode resource.Quantity `yaml:"claudeCode"`
	Codex      resource.Quantity `yaml:"codex"`
	OpenCode   resource.Quantity `yaml:"openCode"`
}

// errMaxReplicas means maxReplicas is below the floor of pods, so the scaler could never add one.
var errMaxReplicas = errors.New("agents.scheduling.maxReplicas must be at least minReplicas and at least 1")

// errScalerConcurrency means the scaler could check no agent.
var errScalerConcurrency = errors.New("agents.scheduling.scalerConcurrency must be at least 1")

// errWarmAfter means a negative idle threshold.
var errWarmAfter = errors.New("agents.scheduling.warmAfterSecs must be at least 0")

// errUnplacedChargeCap means a cap below one stride.
var errUnplacedChargeCap = errors.New("agents.scheduling.unplacedChargeCap must be at least 1")

// errColdAfter means a negative cold threshold.
var errColdAfter = errors.New("agents.scheduling.coldAfterSecs must be at least 0")

// errPoolSize means a negative number of pool pods per tenant.
var errPoolSize = errors.New("agents.pool.size must be at least 0")

// errStartingRunAllowance means a harness has no positive starting-run allowance.
var errStartingRunAllowance = errors.New("agents.scheduling.startingRunAllowance: claudeCode, codex and openCode must each be a positive quantity")

// EnvironmentSize is a sandbox's CPU, memory and local disk.
type EnvironmentSize struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
	Disk   string `yaml:"disk"`
}

// PolicyConfig configures the in-process OPA policy evaluator.
type PolicyConfig struct {
	// BundleEndpoint is the base URL for the policy-service bundle API.
	// e.g. http://kora-policy-service.kora-system.svc/api/v1/policy/bundles
	BundleEndpoint         string `yaml:"bundleEndpoint"`
	BundlePollIntervalSecs int    `yaml:"bundlePollIntervalSecs"`
}

// DraftsConfig configures the agent type draft reaper. Abandoned drafts are
// swept after the retention window. See docs/adr/2026-07-17-agent-builder.md.
type DraftsConfig struct {
	// ReaperIntervalSecs is how often the draft reaper sweeps. Defaults to
	// hourly when <= 0.
	ReaperIntervalSecs int `yaml:"reaperIntervalSecs"`
	// RetentionDays is how long an untouched draft survives before the reaper
	// deletes it. Defaults to 30 days when <= 0.
	RetentionDays int `yaml:"retentionDays"`
}

// ReaperInterval returns the configured sweep interval, defaulting to 1 hour.
func (c *DraftsConfig) ReaperInterval() time.Duration {
	if c.ReaperIntervalSecs <= 0 {
		return time.Hour
	}
	return time.Duration(c.ReaperIntervalSecs) * time.Second
}

// RetentionDuration returns the configured draft retention, defaulting to 30 days.
func (c *DraftsConfig) RetentionDuration() time.Duration {
	if c.RetentionDays <= 0 {
		return 30 * 24 * time.Hour
	}
	return time.Duration(c.RetentionDays) * 24 * time.Hour
}

// BundlePollInterval returns the configured poll interval, defaulting to 30s.
func (c *PolicyConfig) BundlePollInterval() time.Duration {
	if c.BundlePollIntervalSecs <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.BundlePollIntervalSecs) * time.Second
}

// ShutdownTimeout returns the server shutdown timeout as a time.Duration.
func (c *Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.Server.ShutdownTimeoutSecs) * time.Second
}

// TenantNamespace returns the k8s namespace for the given tenant ID.
func (c *Config) TenantNamespace(tenantID string) string {
	return c.Kubernetes.TenantNamespacePrefix + tenantID
}

// Current holds all non-secret configuration for kora-agents.
// Secrets (Postgres DSN) must be supplied via environment variables.
var Current = config.MustLoadService[Config]("cmd/kora-agents", config.Environment())

// Validate rejects an in-cluster config that would mint identities in an
// empty trust domain ("spiffe:///tenant/..."). main calls it at startup; the
// base YAML carries no trust domain on purpose, so it cannot run at load.
func Validate(cfg *Config) error {
	if cfg.Kubernetes.InCluster && cfg.Platform.TrustDomain == "" {
		return errors.New("platform.trustDomain must be set when kubernetes.inCluster is true")
	}
	if _, err := landlockmode.Parse(cfg.Agents.SessionManager.Landlock); err != nil {
		return err
	}
	if s := cfg.Agents.Scheduling; s.MaxReplicas < max(s.MinReplicas, 1) {
		return errMaxReplicas
	}
	if cfg.Agents.Scheduling.ScalerConcurrency < 1 {
		return errScalerConcurrency
	}
	if cfg.Agents.Scheduling.WarmAfterSecs < 0 {
		return errWarmAfter
	}
	if cfg.Agents.Scheduling.UnplacedChargeCap < 1 {
		return errUnplacedChargeCap
	}
	if cfg.Agents.Scheduling.ColdAfterSecs < 0 {
		return errColdAfter
	}
	if cfg.Agents.Pool.Size < 0 {
		return errPoolSize
	}
	a := cfg.Agents.Scheduling.StartingRunAllowance
	for _, q := range []resource.Quantity{a.ClaudeCode, a.Codex, a.OpenCode} {
		if q.Sign() <= 0 {
			return errStartingRunAllowance
		}
	}
	return nil
}
