package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/agents/sandbox/landlockmode"
	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/brand"
	identityproxyclient "github.com/runkora/kora/backend/internal/platform/clients/identityproxy"
	smclient "github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/harnesses"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/token"
	"go.opentelemetry.io/otel/propagation"
)

// ControllerConfig holds defaults that the controller applies to new sessions.
type ControllerConfig struct {
	// WrapperPath is the path to kora-session-runner. When set, every agent
	// subprocess runs through it, applying Landlock (docs/adr/2026-06-04-per-session-home-isolation.md).
	WrapperPath string
	// ShellPath is the kora-shell proxy OpenCode is pointed at. Claude Code and
	// Codex resolve it from the image.
	ShellPath string
	// ClaudeBare enables Claude Code's bare mode (required in containers).
	ClaudeBare bool
	// SelfPort is the port this session-manager listens on. kora-runtime-mcp
	// uses it to call back for provision_sandbox requests.
	SelfPort int
	// WorkspacesBasePath is the base directory for run workspaces (e.g. /workspaces).
	// Used to set WORKSPACE env var for Claude and to write sandbox endpoint files.
	WorkspacesBasePath string

	// InferenceGatewayURL is the base URL of the kora inference gateway.
	// Written into the per-run Codex config.toml and OpenCode config.
	InferenceGatewayURL string

	// ToolGatewayURL is the in-mesh base URL of the MCP tool-gateway, written
	// into the per-run MCP config so agents reach governed tools through it.
	ToolGatewayURL string

	// OTLPEndpoint is the platform collector Claude Code exports to. Empty
	// disables its telemetry.
	OTLPEndpoint string
	// OTLPProtocol is the OTLP protocol of OTLPEndpoint, passed to Claude Code.
	OTLPProtocol string

	// Landlock is the mode kora-session-runner applies to every run.
	Landlock landlockmode.Mode

	// IsolationErr, when set, is why this pod cannot confine agents. The pod
	// fails readiness with it, so no run lands here.
	IsolationErr error

	// Brand names the product where a runner shows the agent a provider name.
	Brand brand.Brand

	// Memory reads the pod's working set and memory limit for GET /memory.
	Memory memoryReader

	// Token reports whether the pod's identity-proxy holds a platform token for GET /health/bound.
	Token tokenReader

	// SkillFiles fetches the files of a run's skills from skills-service. Nil
	// starts a run with the skills the store already holds files for.
	SkillFiles blobFetcher
}

// tokenReader reports whether the pod's identity-proxy holds a platform token.
type tokenReader interface {
	TokenReady(ctx context.Context) error
}

// Controller implements the session-manager's internal HTTP API.
// kora-agents calls this API to create sessions, send messages, and
// terminate runs. It is NOT exposed to external traffic.
// expectedCaller is the SYSTEM principal permitted to drive sessions. Only
// kora-agents calls this API (internal/platform/clients/sessionmanager), so
// this is a constant rather than configuration: there is no deployment in which
// a different component should be able to start, message or kill a run, and a
// config key for it would only be a way to widen that by accident.
const expectedCaller = "kora-agents"

type Controller struct {
	logger logging.Logger
	cfg    ControllerConfig
	// verifier validates the platform token on every session route. Always set:
	// there is no unauthenticated mode.
	verifier *token.Verifier
	registry *Registry
	// skills holds the files of the skills this pod's runs start with.
	skills *skillStore
}

// NewController creates a session-manager HTTP controller.
//
// verifier is required. Authentication is not optional and has no off switch:
// local development runs in Kubernetes with a real identity service
// (docs/adr/2026-07-10-kubernetes-only-local-development.md), so there is no
// configuration in which this API should answer an unauthenticated caller.
func NewController(logger logging.Logger, cfg ControllerConfig, registry *Registry, verifier *token.Verifier) *Controller {
	return &Controller{
		logger:   logger,
		cfg:      cfg,
		verifier: verifier,
		registry: registry,
		skills:   newSkillStore(cfg.WorkspacesBasePath, cfg.SkillFiles, logger),
	}
}

func (c *Controller) GroupedBy() string { return "" }

// Middleware authenticates the session-control API.
//
// Three route classes, three postures:
//
//   - GET /health is open. The pod's readiness probe hits it
//     (internal/agents/k8s.go buildSessionManagerStatefulSet) and the kubelet has no
//     platform token to present. It exposes liveness and a session count only.
//
//   - /internal/* is open at the application layer but restricted to the pod's
//     own loopback interface. Its only callers are kora-runtime-mcp and
//     kora-shell, which are child processes of the agent subprocess inside
//     THIS container calling http://localhost:8090. They hold no platform
//     token and cannot obtain one: the call never leaves the pod, so the
//     identity-proxy ext_proc sidecar never sees it, and there is no inbound
//     request to forward a bearer from. Loopback is therefore the only
//     identity signal available. Off-pod traffic arrives through the Envoy
//     inbound listener with a non-loopback source (Istio uses 127.0.0.6 for
//     inbound passthrough, deliberately not matched here) and is rejected;
//     the mesh AuthorizationPolicy rejects it a layer earlier.
//
//   - Everything else — the session-control surface that can start, message,
//     interrupt, and kill any run — requires a valid platform token AND that
//     the token belongs to kora-agents, the sole intended caller.
//
// There is no unauthenticated mode. The token check and the caller check are
// one decision, not two switches: the caller check reads the identity the
// token check establishes, so it can never run without it.
func (c *Controller) Middleware() mw.MiddlewareHandler {
	return func(next http.Handler) http.Handler {
		authed := mw.MiddlewareChain(
			mw.AuthMiddleware(c.verifier, c.logger),
			mw.RequireSystemCaller(c.logger, expectedCaller),
		)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/health":
				next.ServeHTTP(w, r)
			case strings.HasPrefix(r.URL.Path, "/internal/"):
				if !isLoopbackRequest(r) {
					ctx := r.Context()
					c.logger.Warn(ctx, "Rejected non-loopback call to session-manager internal route",
						logging.Field{Key: "path", Value: r.URL.Path},
						logging.Field{Key: "remote_addr", Value: r.RemoteAddr},
					)
					apiErr := api.ForbiddenError(api.ErrCodeForbidden, "internal routes are reachable only from within the agent pod", nil)
					api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
					return
				}
				next.ServeHTTP(w, r)
			default:
				authed.ServeHTTP(w, r)
			}
		})
	}
}

// isLoopbackRequest reports whether the request originated on this pod's
// loopback interface.
//
// Only 127.0.0.1 and ::1 count. Istio's inbound passthrough sources requests
// from 127.0.0.6, which IS a loopback address by net.IP.IsLoopback but means
// "arrived from off-pod through Envoy" — exactly the traffic these routes must
// refuse — so the check is an explicit match, not IsLoopback.
func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr == netip.MustParseAddr("127.0.0.1") || addr == netip.MustParseAddr("::1")
}

func (c *Controller) Boot(mux *api.Mux) {
	mux.Handle("GET /health", c.handleHealth)
	mux.Handle("GET /memory", c.handleMemory)
	mux.Handle("GET /health/bound", c.handleBound)
	mux.Handle("POST /session", c.handleCreateSession)
	mux.Handle("POST /session/{runID}/messages", c.handleSendMessage)
	mux.Handle("POST /session/{runID}/tool-results", c.handleSendToolResult)
	mux.Handle("POST /session/{runID}/interrupt", c.handleInterruptSession)
	mux.Handle("DELETE /session/{runID}", c.handleCloseSession)
	mux.Handle("POST /internal/session/{runID}/provision-sandbox", c.handleProvisionSandbox)
	mux.Handle("POST /internal/session/{runID}/replace-environment", c.handleReplaceEnvironment)
	mux.Handle("GET /internal/session/{runID}/environments", c.handleListEnvironments)
	mux.Handle("GET /internal/session/{runID}/sandbox", c.handleGetSandbox)
}

// handleHealth is the readiness probe with the active session count. A draining
// pod, or one that cannot confine agents, answers 503.
func (c *Controller) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c.cfg.IsolationErr != nil {
		api.JSON(ctx, w, c.logger, http.StatusServiceUnavailable, map[string]any{
			"status":  "isolation_unavailable",
			"message": c.cfg.IsolationErr.Error(),
		})
		return
	}
	// A draining pod fails readiness so new runs go to another pod.
	if c.registry.Draining() {
		api.JSON(ctx, w, c.logger, http.StatusServiceUnavailable, map[string]any{
			"status":          "draining",
			"active_sessions": c.registry.ActiveCount(),
		})
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{
		"status":          "ok",
		"active_sessions": c.registry.ActiveCount(),
	})
}

// handleMemory reports the pod's working set and memory.max, which kora-agents places runs by.
func (c *Controller) handleMemory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	report, err := c.cfg.Memory.ReadMemory()
	if err != nil {
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to read pod memory", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, report)
}

// handleBound serves GET /health/bound: 200 once the pod's identity-proxy holds
// a platform token. kora-agents calls it on a pod it has just bound to an agent.
// The call reaches the pod only when Envoy presents the agent certificate, and
// the 200 adds that the agent token is in place (docs/adr/2026-11-22-agent-cold-tier.md).
func (c *Controller) handleBound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// kora-agents polls this route during a bind, and a 503 is the expected answer until the token lands.
	err := c.cfg.Token.TokenReady(ctx)
	switch {
	case errors.Is(err, identityproxyclient.ErrNoToken):
		api.JSON(ctx, w, c.logger, http.StatusServiceUnavailable, map[string]string{"status": "unbound"})
		return
	case err != nil:
		apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "the pod cannot reach its identity-proxy", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]string{"status": "bound"})
}

// CreateSessionRequest is the body for POST /session.
//
// Note: there is an independent CreateSessionRequest in
// internal/platform/clients/sessionmanager/client.go. The two structs are kept
// separate because the client package cannot import the server package (the
// dependency direction would be backwards).
type CreateSessionRequest struct {
	RunID        string `json:"run_id"`
	AgentTypeID  string `json:"agent_type_id"`
	AgentSlug    string `json:"agent_slug"`
	TenantID     string `json:"tenant_id"`
	Framework    string `json:"framework"`
	Model        string `json:"model"`
	SystemPrompt string `json:"system_prompt"`
	// MCPServers are the distinct MCP servers the agent has tool grants on; one
	// governed endpoint (/v1/mcp/<server>) is provisioned per entry.
	MCPServers []string `json:"mcp_servers"`
	// Guardrails are the run's thresholds from kora-agents; zero fields take
	// this pod's defaults (docs/adr/2026-09-29-agent-run-guardrails.md).
	Guardrails RunGuardrails `json:"guardrails"`
	// IdleTimeoutSecs is how long the run may stay idle before its session
	// closes, chosen by kora-agents from how the run started. Zero takes this
	// pod's session.idleTimeoutSecs.
	IdleTimeoutSecs int `json:"idle_timeout_secs"`
	// Triggered marks a run a trigger started. A turn that errors with no
	// output fails such a run, until a person messages it.
	Triggered bool `json:"triggered"`
	// Skills are the bundle skills the run starts with, in bundle order, by
	// manifest. The runner copies them from the store where every harness reads
	// them as a skills root.
	Skills []SessionSkill `json:"skills"`
	Record *StartRecord   `json:"record,omitempty"`
}

// SessionSkill and SkillFile are the wire form of a skill and its manifest,
// shared with the client, which owns the rule that checks them.
type (
	StartRecord  = smclient.StartRecord
	SessionSkill = smclient.SessionSkill
	SkillFile    = smclient.SkillFile
)

// RunGuardrails is the wire form of a run's guardrails.
type RunGuardrails struct {
	SandboxProvisionAttempts    int `json:"sandbox_provision_attempts"`
	SandboxProvisionBackoffSecs int `json:"sandbox_provision_backoff_secs"`
	SandboxProvisionBudgetSecs  int `json:"sandbox_provision_budget_secs"`
	RepeatedCallWarn            int `json:"repeated_call_warn"`
	RepeatedCallPause           int `json:"repeated_call_pause"`
	WaitRearmWarn               int `json:"wait_rearm_warn"`
	WaitRearmPause              int `json:"wait_rearm_pause"`
}

// guardrails converts the wire form; zero stays zero, for the registry's fallback.
func (g RunGuardrails) guardrails() Guardrails {
	return Guardrails{
		SandboxProvisionAttempts: g.SandboxProvisionAttempts,
		SandboxProvisionBackoff:  time.Duration(g.SandboxProvisionBackoffSecs) * time.Second,
		SandboxProvisionBudget:   time.Duration(g.SandboxProvisionBudgetSecs) * time.Second,
		RepeatedCallWarn:         g.RepeatedCallWarn,
		RepeatedCallPause:        g.RepeatedCallPause,
		WaitRearmWarn:            g.WaitRearmWarn,
		WaitRearmPause:           g.WaitRearmPause,
	}
}

// idleTimeoutFromSecs converts a wire timeout. Zero and negative values mean
// unset, and stay zero for the registry's fallback.
func idleTimeoutFromSecs(secs int) time.Duration {
	if secs <= 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// validRunID admits the UUIDs kora-agents mints and nothing that could leave
// the workspaces directory: the run ID becomes a path segment under
// WorkspacesBasePath, so a separator or a dot-only segment would let a caller
// place a run's files, and its Landlock scope, outside its own workspace.
var validRunID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (c *Controller) sessionConflict(ctx context.Context, w http.ResponseWriter, req *CreateSessionRequest, record *StartRecord) {
	details := map[string]any{"run_id": req.RunID}
	if req.Record != nil && record != nil {
		details["record"] = record
	}
	api.ErrorResponse(ctx, w, c.logger, api.ConflictError(api.ErrCodeResourceExists, "session already exists", details), nil)
}

// handleCreateSession starts an agent subprocess for the given run. The
// Framework field selects the ACP profile.
func (c *Controller) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req CreateSessionRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	// The model comes from the agent type in the platform; there is no fallback.
	if req.RunID == "" || req.AgentTypeID == "" || req.TenantID == "" || req.Model == "" {
		apiErr := api.ValidationError(api.ErrCodeMissingField, "run_id, agent_type_id, tenant_id, and model are required", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}
	if !validRunID.MatchString(req.RunID) {
		apiErr := api.ValidationError(api.ErrCodeInvalidField, "run_id must be a single path-safe segment", map[string]any{"field": "run_id"})
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}

	// A retry need not fetch a different skill manifest to discover that
	// the original session already exists.
	if req.Record != nil {
		if record, exists := c.registry.startRecord(req.RunID, req.TenantID, req.AgentTypeID); exists {
			c.sessionConflict(ctx, w, &req, record)
			return
		}
	}
	runToken, ok := c.prepareRun(w, r, req)
	if !ok {
		return
	}

	profile, framework, inferenceURL, ok := c.profileFor(ctx, req, runToken)
	if !ok {
		apiErr := api.ValidationError(api.ErrCodeInvalidField, fmt.Sprintf("unsupported framework %q", req.Framework), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}
	if !c.prepareSkills(ctx, w, &req) {
		return
	}
	runner := newACPRunner(acpRunnerConfig{
		Profile: profile, Framework: framework, WrapperPath: c.cfg.WrapperPath, RunID: req.RunID, Model: req.Model, Logger: c.logger,
		Skills: req.Skills, SkillStore: c.skills,
	})

	cfg := SessionConfig{
		RunID:        req.RunID,
		Record:       req.Record,
		AgentTypeID:  req.AgentTypeID,
		TenantID:     req.TenantID,
		Runner:       runner,
		Model:        req.Model,
		InferenceURL: inferenceURL,
		Guardrails:   req.Guardrails.guardrails(),
		IdleTimeout:  idleTimeoutFromSecs(req.IdleTimeoutSecs),
		Triggered:    req.Triggered,
	}

	if err := c.registry.Create(ctx, cfg); err != nil {
		if errors.Is(err, ErrDraining) {
			apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "session-manager is draining", nil)
			api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
			return
		}
		if errors.Is(err, ErrSessionExists) {
			record, _ := c.registry.startRecord(req.RunID, req.TenantID, req.AgentTypeID)
			c.sessionConflict(ctx, w, &req, record)
			return
		}
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to create session", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusCreated, map[string]any{"run_id": req.RunID})
}

func (c *Controller) prepareSkills(ctx context.Context, w http.ResponseWriter, req *CreateSessionRequest) bool {
	// The files a run's skills need are fetched before the session exists, so
	// a skills-service that fails sends kora-agents to retry the start. A
	// bundle the agent may not use fails the start.
	err := c.skills.prepare(ctx, req.RunID, req.Skills)
	if errors.Is(err, skillsclient.ErrBundleForbidden) {
		apiErr := api.ForbiddenError(api.ErrCodeForbidden, "the agent may not use a skill bundle of the run", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return false
	}
	if err != nil {
		apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "the run's skill files could not be fetched", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return false
	}
	return true
}

// profileFor is the ACP profile for the request's framework, the framework's
// log label and the run's inference URL. ok is false for an unknown framework.
func (c *Controller) profileFor(ctx context.Context, req CreateSessionRequest, runToken string) (profile acpProfile, framework, inferenceURL string, ok bool) {
	framework = req.Framework
	switch req.Framework {
	case "claude-code", "":
		// Empty framework also routes to claude-code: rows that pre-date
		// service.CreateAgentType's empty→claude-code defaulting still carry
		// the migration's NOT NULL DEFAULT '' value.
		framework = "claude-code"
		extraEnv := c.runEnv(req.RunID, runToken)
		// Run identity travels as a base-URL path prefix: point this subprocess at
		// {gateway}/run/{run_id} so the gateway can attribute and enforce per-run
		// budgets. Transparent to the agent runtime; withRunEnv drops the
		// inherited pod-level value. See docs/adr/2026-06-10-hierarchical-budget-enforcement.md.
		if base := os.Getenv("ANTHROPIC_BASE_URL"); base != "" {
			inferenceURL = fmt.Sprintf("%s/run/%s", strings.TrimRight(base, "/"), req.RunID)
			extraEnv = append(extraEnv, "ANTHROPIC_BASE_URL="+inferenceURL)
		}
		extraEnv = append(extraEnv, claudeTelemetryEnv(ctx, c.cfg.OTLPEndpoint, c.cfg.OTLPProtocol, req.RunID, req.TenantID, req.AgentTypeID, req.AgentSlug)...)
		profile = &claudeProfile{cfg: ClaudeRunnerConfig{
			Model:             req.Model,
			SystemPrompt:      req.SystemPrompt,
			Bare:              c.cfg.ClaudeBare,
			SessionManagerURL: fmt.Sprintf("http://localhost:%d", c.cfg.SelfPort),
			ToolGatewayURL:    toolGatewayURLForRun(c.cfg.ToolGatewayURL, req.RunID),
			MCPServers:        req.MCPServers,
			RunID:             req.RunID,
			ExtraEnv:          extraEnv,
		}}
	case "codex":
		inferenceURL = inferenceURLForRun(c.cfg.InferenceGatewayURL, req.RunID)
		profile = &codexProfile{cfg: CodexRunnerConfig{
			Model:               req.Model,
			InferenceGatewayURL: c.cfg.InferenceGatewayURL,
			Logger:              c.logger,
			TraceCtx:            context.WithoutCancel(ctx),
			RunID:               req.RunID,
			SystemPrompt:        req.SystemPrompt,
			ExtraEnv:            c.runEnv(req.RunID, runToken),
			SessionManagerURL:   fmt.Sprintf("http://localhost:%d", c.cfg.SelfPort),
			ToolGatewayURL:      toolGatewayURLForRun(c.cfg.ToolGatewayURL, req.RunID),
			MCPServers:          req.MCPServers,
			Brand:               c.cfg.Brand,
		}}
	case "opencode":
		inferenceURL = inferenceURLForRun(c.cfg.InferenceGatewayURL, req.RunID)
		profile = &openCodeProfile{cfg: OpenCodeRunnerConfig{
			ShellPath:           c.cfg.ShellPath,
			Model:               req.Model,
			InferenceGatewayURL: c.cfg.InferenceGatewayURL,
			RunID:               req.RunID,
			SystemPrompt:        req.SystemPrompt,
			ExtraEnv:            c.runEnv(req.RunID, runToken),
			SessionManagerURL:   fmt.Sprintf("http://localhost:%d", c.cfg.SelfPort),
			ToolGatewayURL:      toolGatewayURLForRun(c.cfg.ToolGatewayURL, req.RunID),
			MCPServers:          req.MCPServers,
			Brand:               c.cfg.Brand,
		}}
	default:
		return nil, "", "", false
	}
	return profile, framework, inferenceURL, true
}

// prepareRun rejects a request no runner can serve and returns the run's token,
// which the runner's environment carries to the agent. Returns false and writes
// the response when the run cannot start.
//
// The framework is checked before the token is written, so a request that
// cannot produce a session leaves nothing behind for the run.
func (c *Controller) prepareRun(w http.ResponseWriter, r *http.Request, req CreateSessionRequest) (string, bool) {
	ctx := r.Context()
	// Empty means claude-code, for rows predating the defaulting in
	// service.CreateAgentType.
	if req.Framework != "" && !harnesses.Valid(req.Framework) {
		apiErr := api.ValidationError(api.ErrCodeInvalidField, fmt.Sprintf("unsupported framework %q", req.Framework), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return "", false
	}

	runToken, err := mintRunToken(c.cfg.WorkspacesBasePath, req.RunID)
	if err != nil {
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to prepare the run", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return "", false
	}
	return runToken, true
}

// runEnv is the per-run environment every agent subprocess needs.
//
// WORKSPACE is where kora-shell reads the sandbox descriptor. The URL and run
// ID let it call back here, which it needs to replace a sandbox whose pod has
// gone. KORA_RUN_TOKEN is how that call proves which run it is: loopback only
// proves the caller is in this pod, which every run here satisfies.
// kora-shell is a child of the agent and inherits this environment.
//
// The install environment uses the sandbox's paths under the run's local dir.
// Claude Code and Codex replay the agent's environment in sandbox commands.
func (c *Controller) runEnv(runID, runToken string) []string {
	workspace := filepath.Join(c.cfg.WorkspacesBasePath, runID)
	env := []string{
		"WORKSPACE=" + workspace,
		fmt.Sprintf("KORA_SESSION_MANAGER_URL=http://localhost:%d", c.cfg.SelfPort),
		"KORA_RUN_ID=" + runID,
		"KORA_RUN_TOKEN=" + runToken,
	}
	if c.cfg.Landlock != "" {
		env = append(env, landlockmode.EnvVar+"="+string(c.cfg.Landlock))
	}
	return append(env, runfs.InstallEnv(runfs.LocalDir(workspace), os.Getenv("PATH"))...)
}

// requireRunToken binds the caller to the run in the path. Returns false and
// writes the response when it cannot.
//
// The run ID is validated first because it becomes a path segment when the
// token is read. handleCreateSession validates the one it is given; this is
// the same guard for an ID that arrives from the URL.
func (c *Controller) requireRunToken(w http.ResponseWriter, r *http.Request, runID string) bool {
	ctx := r.Context()
	if !validRunID.MatchString(runID) {
		c.logger.Warn(ctx, "Rejected internal call with an unusable run id",
			logging.Field{Key: "path", Value: r.URL.Path},
		)
		apiErr := api.ValidationError(api.ErrCodeInvalidField, "run_id must be a single path-safe segment", map[string]any{"field": "run_id"})
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return false
	}
	if verifyRunToken(c.cfg.WorkspacesBasePath, runID, r.Header.Get(runTokenHeader)) {
		return true
	}
	c.logger.Warn(ctx, "Rejected internal call without this run's token",
		logging.Field{Key: "path", Value: r.URL.Path},
		logging.Field{Key: "run_id", Value: runID},
	)
	apiErr := api.ForbiddenError(api.ErrCodeForbidden, "caller is not this run", map[string]any{"run_id": runID})
	api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
	return false
}

// SendMessageRequest is the body for POST /session/{runID}/messages.
type SendMessageRequest struct {
	Content string `json:"content"`
	// IdleTimeoutSecs, when above zero, replaces the session's idle timeout from
	// this message on: kora-agents sets it when a person messages a trigger run.
	IdleTimeoutSecs int `json:"idle_timeout_secs"`
	// FromPerson marks a message a person sent, which moves a trigger run to a person's.
	FromPerson bool `json:"from_person"`
	// From names who sent the message. The session manager turns it into the header line the agent reads.
	// kora-agents sets it from the verified token, never from the message body. Nil sends no header.
	From *MessageFrom `json:"from,omitempty"`
}

// handleSendMessage delivers a user message to an active session.
func (c *Controller) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")

	var req SendMessageRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	if req.Content == "" {
		apiErr := api.ValidationError(api.ErrCodeMissingField, "content is required", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}

	// The switch comes before delivery, so a turn that ends while the message
	// is on its way already belongs to a person.
	wasTriggered := req.FromPerson && c.registry.SetTriggered(runID, false)
	if err := c.registry.Send(ctx, runID, req.From.header(c.registry.brand.ProductName()), req.Content); err != nil {
		if wasTriggered {
			c.registry.SetTriggered(runID, true)
		}
		if errors.Is(err, ErrSessionNotFound) {
			apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "session not found", map[string]any{"run_id": runID})
			api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
			return
		}
		if errors.Is(err, ErrResuming) {
			apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "session is resuming, retry", nil)
			api.ErrorResponse(ctx, w, c.logger, apiErr, err)
			return
		}
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to send message", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}
	// Only a delivered message changes the timeout. The turn it starts is far from over.
	if req.IdleTimeoutSecs > 0 {
		if err := c.registry.SetIdleTimeout(runID, idleTimeoutFromSecs(req.IdleTimeoutSecs)); err != nil {
			c.logger.Warn(ctx, "Failed to apply the idle timeout after a message",
				logging.Field{Key: "run_id", Value: runID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	}

	api.NoBody(w, http.StatusAccepted)
}

// SendToolResultRequest is the body for POST /session/{runID}/tool-results.
type SendToolResultRequest struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
}

// handleSendToolResult answers the agent's pending question or elicitation
// keyed by tool_use_id. An id with no pending request is accepted and changes nothing.
func (c *Controller) handleSendToolResult(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")

	var req SendToolResultRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	if req.ToolUseID == "" {
		apiErr := api.ValidationError(api.ErrCodeMissingField, "tool_use_id is required", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}

	if err := c.registry.SendToolResult(ctx, runID, req.ToolUseID, req.Content); err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "session not found", map[string]any{"run_id": runID})
			api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
			return
		}
		if errors.Is(err, ErrNoPendingRequest) {
			api.NoBody(w, http.StatusAccepted)
			return
		}
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to send tool result", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}

	api.NoBody(w, http.StatusAccepted)
}

// handleInterruptSession stops the subprocess's current in-progress turn. The
// session and subprocess remain alive.
func (c *Controller) handleInterruptSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")

	if err := c.registry.Interrupt(ctx, runID); err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "session not found", map[string]any{"run_id": runID})
			api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
			return
		}
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to interrupt session", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}

	api.NoBody(w, http.StatusAccepted)
}

// handleCloseSession terminates a session and cleans up the subprocess.
func (c *Controller) handleCloseSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")

	if err := c.registry.Close(ctx, runID); err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "session not found", map[string]any{"run_id": runID})
			api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
			return
		}
		apiErr := api.InternalError(api.ErrCodeInternalError, "failed to close session", nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

// sandboxRequest is what kora-runtime-mcp and kora-shell send to provision
// or replace a sandbox. Environment is empty for the current or default one.
type sandboxRequest struct {
	Environment string `json:"environment"`
}

// handleProvisionSandbox is called by kora-runtime-mcp (running inside the agent)
// to provision a sandbox pod. It delegates to kora-agents then writes the
// gRPC endpoint to disk so kora-shell can route Bash commands to the sandbox.
func (c *Controller) handleProvisionSandbox(w http.ResponseWriter, r *http.Request) {
	c.serveSandbox(w, r, false)
}

// handleReplaceEnvironment replaces the run's sandbox with one in another environment.
// kora-agents checks the name and refuses a replacement without one.
func (c *Controller) handleReplaceEnvironment(w http.ResponseWriter, r *http.Request) {
	c.serveSandbox(w, r, true)
}

// serveSandbox provisions the run's sandbox, or replaces it when replace is set.
func (c *Controller) serveSandbox(w http.ResponseWriter, r *http.Request, replace bool) {
	ctx := r.Context()
	runID := r.PathValue("runID")
	if !c.requireRunToken(w, r, runID) {
		return
	}
	var req sandboxRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	endpoint, err := c.registry.ProvisionSandbox(ctx, runID, req.Environment, replace)
	if err != nil {
		c.writeSandboxError(ctx, w, runID, err, "failed to provision sandbox")
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"endpoint": endpoint})
}

// handleListEnvironments lists the environments the run's agent may use.
func (c *Controller) handleListEnvironments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")
	if !c.requireRunToken(w, r, runID) {
		return
	}
	envs, err := c.registry.ListEnvironments(ctx, runID)
	if err != nil {
		c.writeSandboxError(ctx, w, runID, err, "failed to list environments")
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, envs)
}

// writeSandboxError maps a sandbox failure to a response. failed is the message of an unexpected failure.
// kora-runtime-mcp and kora-shell relay messages for the model as the tool error.
func (c *Controller) writeSandboxError(ctx context.Context, w http.ResponseWriter, runID string, err error, failed string) {
	switch {
	case errors.Is(err, ErrSessionNotFound):
		// A run this pod does not host is a caller aimed at the wrong session,
		// which a 500 would bury among ordinary Kubernetes failures.
		apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "session not found", map[string]any{"run_id": runID})
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
	case errors.Is(err, ErrSandboxLost):
		apiErr := api.ServiceUnavailableError(events.RunErrorSandboxLost, c.registry.sandboxLostMessage(runID), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
	case errors.Is(err, errSandboxFolder):
		// The reason is fixed text that names no node, address or port.
		apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, err.Error(), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
	case errors.Is(err, ErrEnvironmentRejected):
		apiErr := api.ConflictError(api.ErrCodeConflict, strings.TrimPrefix(err.Error(), ErrEnvironmentRejected.Error()+": "), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
	case errors.Is(err, ErrSandboxLimit):
		// A 403, which the runtime relays to the agent as the tool error and does not retry.
		apiErr := api.ForbiddenError(api.ErrCodeLimitExceeded, strings.TrimPrefix(err.Error(), ErrSandboxLimit.Error()+": "), nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
	default:
		apiErr := api.InternalError(api.ErrCodeInternalError, failed, nil)
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
	}
}

// handleGetSandbox reports this run's sandbox, or 404 if it has none.
//
// kora-shell asks when the workspace descriptor is missing, which the agent can
// arrange by deleting it. On 404 it refuses the command and tells the agent to
// provision a sandbox.
func (c *Controller) handleGetSandbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("runID")
	if !c.requireRunToken(w, r, runID) {
		return
	}

	sandbox, ok, err := c.registry.Sandbox(ctx, runID)
	if err != nil {
		// Not 404: a lookup we could not complete says nothing about whether
		// the run has a sandbox.
		apiErr := api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "could not determine this run's sandbox", map[string]any{"run_id": runID})
		api.ErrorResponse(ctx, w, c.logger, apiErr, err)
		return
	}
	if !ok {
		apiErr := api.NotFoundError(api.ErrCodeResourceNotFound, "no sandbox for this run", map[string]any{"run_id": runID})
		api.ErrorResponse(ctx, w, c.logger, apiErr, nil)
		return
	}

	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{
		"endpoint":   sandbox.Endpoint,
		"exec_token": sandbox.ExecToken,
	})
}

// inferenceURLForRun builds the per-run inference base URL used for
// summarization and per-run budget attribution.
func inferenceURLForRun(gatewayURL, runID string) string {
	return fmt.Sprintf("%s/run/%s", strings.TrimRight(gatewayURL, "/"), runID)
}

// toolGatewayURLForRun builds the per-run tool-gateway base URL written into
// the per-run MCP config. Run identity travels as the same /run/{run_id} path
// prefix the inference gateway uses, so MCP traffic carries run identity for
// delegation binding and attribution (docs/adr/2026-07-23-delegated-agent-identity.md,
// Decision 4). An empty gateway URL stays empty — no governed MCP entries.
func toolGatewayURLForRun(gatewayURL, runID string) string {
	if gatewayURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/run/%s", strings.TrimRight(gatewayURL, "/"), runID)
}

// claudeTelemetryEnv returns the environment that has Claude Code export its
// traces, metrics and events to the platform collector, with every turn a child
// of the span in ctx. Empty when no endpoint is configured, matching the
// platform services. See docs/adr/2026-09-18-agent-runtime-trace-propagation.md.
func claudeTelemetryEnv(ctx context.Context, endpoint, protocol, runID, tenantID, agentID, agentSlug string) []string {
	if endpoint == "" {
		return nil
	}
	env := []string{
		"CLAUDE_CODE_ENABLE_TELEMETRY=1",
		"CLAUDE_CODE_ENHANCED_TELEMETRY_BETA=1",
		"OTEL_TRACES_EXPORTER=otlp",
		"OTEL_METRICS_EXPORTER=otlp",
		"OTEL_LOGS_EXPORTER=otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL=" + protocol,
		"OTEL_EXPORTER_OTLP_ENDPOINT=" + endpoint,
		// ANTHROPIC_BASE_URL points at the inference gateway, and Claude Code
		// only sends traceparent to a non-Anthropic base URL when told to.
		"CLAUDE_CODE_PROPAGATE_TRACEPARENT=1",
		"OTEL_RESOURCE_ATTRIBUTES=" + resourceAttributes(runID, tenantID, agentID, agentSlug),
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	for _, key := range carrier.Keys() {
		env = append(env, strings.ToUpper(key)+"="+carrier.Get(key))
	}
	return env
}

// resourceAttributes renders the run's identifiers as an OTEL_RESOURCE_ATTRIBUTES
// value. The agent slug is omitted when empty, as from an older kora-agents.
func resourceAttributes(runID, tenantID, agentID, agentSlug string) string {
	attrs := []string{
		string(observability.RunIDKey) + "=" + runID,
		string(observability.TenantIDKey) + "=" + tenantID,
		string(observability.AgentIDKey) + "=" + agentID,
	}
	if agentSlug != "" {
		attrs = append(attrs, string(observability.AgentSlugKey)+"="+agentSlug)
	}
	return strings.Join(attrs, ",")
}
