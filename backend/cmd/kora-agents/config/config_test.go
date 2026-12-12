package agentsConfig

import (
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/runkora/kora/backend/internal/agents"
	"github.com/runkora/kora/backend/internal/platform/config"
)

func TestBaseDefaults_NoLocalRegistryOrTrustDomain(t *testing.T) {
	cfg, err := config.LoadService[Config]("cmd/kora-agents", "production")
	if err != nil {
		t.Fatalf("load base config: %v", err)
	}
	if cfg.Agents.SessionManagerImage != "ghcr.io/runkora/kora-session-manager:latest" {
		t.Errorf("sessionManagerImage = %q, want the ghcr.io default", cfg.Agents.SessionManagerImage)
	}
	if cfg.Agents.SandboxImage != "ghcr.io/runkora/kora-sandbox-base:latest" {
		t.Errorf("sandboxImage = %q, want the ghcr.io default", cfg.Agents.SandboxImage)
	}
	if cfg.Platform.TrustDomain != "" {
		t.Errorf("trustDomain = %q, want empty so the chart must render it", cfg.Platform.TrustDomain)
	}
	if cfg.Kubernetes.SystemNamespace != "kora-system" {
		t.Errorf("systemNamespace = %q, want the kora-system default", cfg.Kubernetes.SystemNamespace)
	}
	if e := cfg.Agents.Environments; e.DefaultSize != (EnvironmentSize{CPU: "2", Memory: "4Gi", Disk: "10Gi"}) || e.MaxSize != e.DefaultSize {
		t.Errorf("environments = %+v, want the documented default and maximum sizes", e)
	}
	if len(cfg.Agents.ImagePullSecrets) != 0 {
		t.Errorf("imagePullSecrets = %v, want none by default", cfg.Agents.ImagePullSecrets)
	}
}

func TestLocalOverlay_KeepsLocalRegistryAndTrustDomain(t *testing.T) {
	cfg, err := config.LoadService[Config]("cmd/kora-agents", "local")
	if err != nil {
		t.Fatalf("load local config: %v", err)
	}
	if cfg.Agents.SessionManagerImage != "kora-registry:5001/kora-session-manager:latest" {
		t.Errorf("sessionManagerImage = %q, want the local registry image", cfg.Agents.SessionManagerImage)
	}
	if cfg.Agents.SandboxImage != "kora-registry:5001/kora-sandbox-base:latest" {
		t.Errorf("sandboxImage = %q, want the local registry image", cfg.Agents.SandboxImage)
	}
	if cfg.Platform.TrustDomain != "runkora.test" {
		t.Errorf("trustDomain = %q, want runkora.test", cfg.Platform.TrustDomain)
	}
}

func TestValidate_Landlock(t *testing.T) {
	for mode, valid := range map[string]bool{"enforce": true, "bestEffort": true, "": true, "off": false} {
		cfg := validConfig()
		cfg.Agents.SessionManager.Landlock = mode
		if err := Validate(cfg); (err == nil) != valid {
			t.Errorf("Validate(landlock=%q) error = %v, want valid %v", mode, err, valid)
		}
	}
}

func TestValidate_RequiresTrustDomainInCluster(t *testing.T) {
	cfg := validConfig()
	cfg.Kubernetes.InCluster = true
	if err := Validate(cfg); err == nil {
		t.Fatal("empty trust domain in cluster must fail validation")
	}
	cfg.Platform.TrustDomain = "runkora.test"
	if err := Validate(cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg.Platform.TrustDomain = ""
	cfg.Kubernetes.InCluster = false
	if err := Validate(cfg); err != nil {
		t.Fatalf("local dev without a trust domain must pass: %v", err)
	}
}

// validConfig passes Validate, for tests that change one field.
func validConfig() *Config {
	cfg := &Config{}
	cfg.Agents.Scheduling.MinReplicas, cfg.Agents.Scheduling.MaxReplicas = 2, 10
	cfg.Agents.Scheduling.ScalerConcurrency = 4
	cfg.Agents.Scheduling.UnplacedChargeCap = agents.DefaultUnplacedChargeCap
	cfg.Agents.Scheduling.StartingRunAllowance = StartingRunAllowance{
		ClaudeCode: resource.MustParse("220Mi"), Codex: resource.MustParse("60Mi"), OpenCode: resource.MustParse("440Mi"),
	}
	return cfg
}

// maxReplicas below the floor of pods, or 0, would stop the scaler from adding a pod.
func TestValidate_MaxReplicas(t *testing.T) {
	for _, tc := range []struct {
		min, max int32
		valid    bool
	}{{2, 10, true}, {2, 2, true}, {0, 1, true}, {3, 2, false}, {0, 0, false}} {
		cfg := validConfig()
		cfg.Agents.Scheduling.MinReplicas, cfg.Agents.Scheduling.MaxReplicas = tc.min, tc.max
		if err := Validate(cfg); (err == nil) != tc.valid {
			t.Errorf("min %d max %d: Validate error = %v, want valid %v", tc.min, tc.max, err, tc.valid)
		}
	}
}

// A scaler concurrency below 1 would check no agent.
func TestValidate_ScalerConcurrency(t *testing.T) {
	for _, n := range []int{0, -1} {
		cfg := validConfig()
		cfg.Agents.Scheduling.ScalerConcurrency = n
		if err := Validate(cfg); !errors.Is(err, errScalerConcurrency) {
			t.Errorf("scalerConcurrency %d: Validate error = %v, want errScalerConcurrency", n, err)
		}
	}
}

// A negative idle threshold is refused, and zero turns the warm tier off.
func TestValidate_WarmAfter(t *testing.T) {
	cfg := validConfig()
	cfg.Agents.Scheduling.WarmAfterSecs = -1
	if err := Validate(cfg); !errors.Is(err, errWarmAfter) {
		t.Errorf("warmAfterSecs -1: Validate error = %v, want errWarmAfter", err)
	}
	cfg.Agents.Scheduling.WarmAfterSecs = 0
	if err := Validate(cfg); err != nil {
		t.Errorf("warmAfterSecs 0: Validate error = %v, want none", err)
	}
}

// A negative cold threshold is refused, and zero keeps every agent at its floor.
func TestValidate_ColdAfter(t *testing.T) {
	cfg := validConfig()
	cfg.Agents.Scheduling.ColdAfterSecs = -1
	if err := Validate(cfg); !errors.Is(err, errColdAfter) {
		t.Errorf("coldAfterSecs -1: Validate error = %v, want errColdAfter", err)
	}
	cfg.Agents.Scheduling.ColdAfterSecs = 0
	if err := Validate(cfg); err != nil {
		t.Errorf("coldAfterSecs 0: Validate error = %v, want none", err)
	}
}

// Every harness needs a positive allowance, or kora-agents does not start.
func TestValidate_StartingRunAllowance(t *testing.T) {
	for name, set := range map[string]func(*StartingRunAllowance){
		"codex missing":       func(a *StartingRunAllowance) { a.Codex = resource.Quantity{} },
		"openCode zero":       func(a *StartingRunAllowance) { a.OpenCode = resource.MustParse("0") },
		"claudeCode negative": func(a *StartingRunAllowance) { a.ClaudeCode = resource.MustParse("-1Mi") },
	} {
		cfg := validConfig()
		set(&cfg.Agents.Scheduling.StartingRunAllowance)
		if err := Validate(cfg); err == nil {
			t.Errorf("%s: Validate passed, want an error", name)
		}
	}
	if err := Validate(validConfig()); err != nil {
		t.Errorf("Validate(valid) = %v", err)
	}
}

// The Kubernetes client allows 50 requests a second with bursts of 100 unless configured otherwise.
func TestBaseDefaults_KubernetesClientRate(t *testing.T) {
	cfg, err := config.LoadService[Config]("cmd/kora-agents", "production")
	if err != nil {
		t.Fatalf("load base config: %v", err)
	}
	if cfg.Kubernetes.ClientQPS != 50 || cfg.Kubernetes.ClientBurst != 100 {
		t.Errorf("client rate = %v qps burst %d, want 50 and 100", cfg.Kubernetes.ClientQPS, cfg.Kubernetes.ClientBurst)
	}
}

func TestValidate_PoolSize(t *testing.T) {
	for size, valid := range map[int32]bool{0: true, 2: true, -1: false} {
		cfg := validConfig()
		cfg.Agents.Pool.Size = size
		if err := Validate(cfg); (err == nil) != valid {
			t.Errorf("pool size %d: Validate error = %v, want valid %v", size, err, valid)
		}
	}
}

// The unplaced charge cap defaults to agents.DefaultUnplacedChargeCap strides, and a value below one fails validation.
func TestUnplacedChargeCap(t *testing.T) {
	cfg, err := config.LoadService[Config]("cmd/kora-agents", "production")
	if err != nil {
		t.Fatalf("load base config: %v", err)
	}
	if got := cfg.Agents.Scheduling.UnplacedChargeCap; got != agents.DefaultUnplacedChargeCap {
		t.Errorf("unplacedChargeCap = %d, want %d", got, agents.DefaultUnplacedChargeCap)
	}
	for cap, valid := range map[int]bool{agents.DefaultUnplacedChargeCap: true, 1: true, 0: false, -4: false} {
		cfg := validConfig()
		cfg.Agents.Scheduling.UnplacedChargeCap = cap
		if err := Validate(cfg); (err == nil) != valid {
			t.Errorf("Validate(unplacedChargeCap=%d) error = %v, want valid %v", cap, err, valid)
		}
	}
}
