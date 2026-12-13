package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/runkora/kora/backend/internal/agents/sandbox/execauth"
	execpb "github.com/runkora/kora/backend/internal/agents/sandbox/proto"
	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// sandboxLivenessTimeout bounds the TCP dial used to check whether a cached
// sandbox endpoint still points at a live pod before reusing it.
const sandboxLivenessTimeout = 2 * time.Second

// egressCanaryMaxWait is the upper bound for waiting on egress to settle after
// a sandbox pod becomes Ready. Istio-proxy, SPIRE workload SVIDs, and the egress
// path can take up to ~60s to warm on a fresh pod — this covers that window with
// a margin, so agents never receive the "ready" signal until a real outbound call
// can actually succeed.
const egressCanaryMaxWait = 90 * time.Second

// egressCanaryInterval is the retry interval for the egress canary probe.
const egressCanaryInterval = 5 * time.Second

// egressCanaryResult is how the egress readiness check ended.
type egressCanaryResult string

const (
	egressCanaryPassed egressCanaryResult = "passed"
	// egressCanarySkipped means the check does not apply: the agent has no host to probe.
	egressCanarySkipped  egressCanaryResult = "skipped"
	egressCanaryTimedOut egressCanaryResult = "timed_out"
)

// canaryHostPattern admits a hostname with an optional port, which is all the
// canary command interpolates into a shell string.
var canaryHostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)

// egressCanaryCommand is the shell command run inside the sandbox to check
// outbound egress to host. Any answer but a gateway error (502 to 504) or no
// answer at all passes: the path works, whatever the upstream says. host must
// already match canaryHostPattern, since it is interpolated into a shell string.
func egressCanaryCommand(host string) string {
	return `code=$(curl -s --max-time 8 -o /dev/null -w '%{http_code}' https://` + host + `/); case "$code" in 000|502|503|504) exit 1;; esac`
}

// stopNote prefixes the first message after an interrupt. Without it the
// resumed model sees only the harness's tool-rejection text and reads the stop
// as the user refusing its work.
func stopNote(product string) string {
	return "[" + product + ": the user stopped your previous turn before it finished. That was their choice, not a tool error or a refusal. Their next message follows.]\n\n"
}

var (
	ErrSessionNotFound = errors.New("session not found")
	ErrSessionExists   = errors.New("session already exists")
	// ErrResuming means a message arrived while the session was resuming after an
	// interrupt and the resume did not finish within resumeWaitTimeout.
	ErrResuming = errors.New("session is resuming")
	// ErrDraining refuses a new session on a pod that is shutting down.
	ErrDraining = errors.New("session-manager is draining")
	// ErrSandboxIncomplete means kora-agents answered without both halves of the
	// descriptor. An endpoint with no token cannot be used, so it is not cached.
	ErrSandboxIncomplete = errors.New("sandbox response missing endpoint or exec token")
)

// resumeWaitTimeout bounds how long a message waits for a session to resume
// after an interrupt. A variable so tests can shorten it.
var resumeWaitTimeout = 30 * time.Second

// SessionConfig holds parameters for creating a new session.
type SessionConfig struct {
	Record      *StartRecord
	RunID       string
	AgentTypeID string
	TenantID    string
	Runner      Runner
	// Model is the effective model the agent runs with; used to generate the
	// run's task summary with the same model. Empty disables summarization.
	Model string
	// InferenceURL is the per-run inference base ({gateway}/run/{runID}) the agent
	// uses. The summary call reuses it so it inherits the agent's identity-proxy
	// token, OPA grant, and per-run budget. Empty disables summarization.
	InferenceURL string
	// Guardrails are this run's thresholds; unset fields take the registry's.
	Guardrails Guardrails
	// IdleTimeout is how long the session may sit idle before it closes. Zero
	// takes the registry's, from session.idleTimeoutSecs.
	IdleTimeout time.Duration
	// Triggered marks a run a trigger started.
	Triggered bool
}

// session represents one active run backed by a CLI subprocess.
type session struct {
	tenantID         string
	agentTypeID      string
	record           *StartRecord
	runID            string
	runner           Runner
	startedAt        time.Time       // when the run started; the pressure monitor kills the newest first
	runCtx           context.Context // canceled when the session closes
	cancel           context.CancelFunc
	done             chan struct{}
	model            string
	inferenceURL     string
	summarizeOnce    sync.Once   // ensures only the first user message triggers summarization
	intentionalClose atomic.Bool // true when closed by timeout or explicit request
	cutByShutdown    atomic.Bool // true when a pod drain hit its deadline, which fails the run
	interruptClose   atomic.Bool // true when stopped by user interrupt: leaves run idle, not completed
	// handoff is set while an interrupted session's resume is in flight and closed
	// once the registry holds the resumed session, or none. Senders wait on it.
	handoff         atomic.Pointer[chan struct{}]
	isIdle          atomic.Bool // true when the agent has completed a turn and is waiting for input
	budgetExhausted atomic.Bool // true when the runner surfaced a BUDGET_EXCEEDED rejection — run ends budget_exhausted, not failed
	stoppedByUser   atomic.Bool // true on a session resumed after an interrupt, until the next message carries stopNote
	// idleTimeout is how long the session may sit idle, in nanoseconds. A person
	// messaging a trigger run changes it, so it is read when the timer is armed.
	idleTimeout atomic.Int64
	// wake tells drain a message was sent, so the idle timer stops before the
	// turn's first event: a provider retrying for minutes emits no turn activity.
	wake chan wakeKind
	// held is set when a turn ended with work in flight, so no idle timer is armed.
	// activity counts the turn events seen, to tell a quiet session from a waking one.
	held     atomic.Bool
	activity atomic.Int64
	// sandbox is this run's descriptor, once provisioned. Kept in memory because
	// the copy in the workspace is one the agent can delete.
	sandbox atomic.Value // Sandbox
	// sandboxLost makes provision requests fail fast once the sandbox could not
	// be replaced, until the user's next message. lostAttempts is how many
	// attempts that took; sandboxEpoch counts user messages, so a retry that
	// fails after the user replied does not re-block them. lostReason is the
	// scheduler's reason when no node could place the sandbox.
	guardrails   Guardrails // this run's thresholds, before the registry's fallback
	sandboxLost  atomic.Bool
	lostAttempts atomic.Int64
	lostReason   atomic.Value // string
	sandboxEpoch atomic.Int64
	lostMu       sync.Mutex // orders userReplied against markSandboxLost
	provisionMu  sync.Mutex
	// guardStopped is set while a loop-guard pause is in flight, so the runner's
	// turn_stopped is recorded as the guardrail's stop, not the user's.
	guardStopped atomic.Bool
	guard        loopGuard
	emptyTurns   emptyTurnGuard
	// failure is the run_error teardown records when the session closed to fail
	// the run. Unset means the process exited on its own.
	failure atomic.Pointer[RunErrorPayload]
	// failureSent is set when the run already reported why it failed.
	failureSent atomic.Bool
	// triggered is set for a run a trigger started, until a person messages it.
	// A turn that errors with no output fails only such a run.
	triggered atomic.Bool
}

// Registry manages all active sessions for this session-manager pod.
type Registry struct {
	logger     logging.Logger
	workspaces string // base path for workspace directories
	notifier   Notifier
	// brand supplies the product name for text sent to the agent.
	brand       productNamer
	summarizer  *summarizer
	idleTimeout time.Duration
	guardrails  Guardrails
	// mountInfo lists this container's mounts, where the node agent's sandbox folder mounts appear.
	mountInfo string
	// folderWait bounds the wait for a sandbox folder mount, and reportGrace how long
	// a node agent failure report must stay before it ends the wait.
	folderWait  time.Duration
	reportGrace time.Duration
	// workGrace is workIdleGrace, a field so tests can shorten it.
	workGrace time.Duration
	// draining is set on SIGTERM. The pod then takes no new sessions and fails readiness.
	draining atomic.Bool
	mu       sync.RWMutex
	sessions map[string]*session
}

// productNamer is the one brand method the registry calls.
type productNamer interface {
	ProductName() string
}

// NewRegistry creates a session registry.
func NewRegistry(logger logging.Logger, workspacesBase string, notifier Notifier, idleTimeout time.Duration, brand productNamer) *Registry {
	return &Registry{
		logger:      logger,
		workspaces:  workspacesBase,
		notifier:    notifier,
		brand:       brand,
		summarizer:  newSummarizer(logger),
		idleTimeout: idleTimeout,
		guardrails:  DefaultGuardrails(),
		mountInfo:   "/proc/self/mountinfo",
		folderWait:  sandboxFolderWait,
		reportGrace: sandboxReportGrace,
		workGrace:   workIdleGrace,
		sessions:    make(map[string]*session),
	}
}

// startRecord only discloses the original record to a retry for the same agent.
func (reg *Registry) startRecord(runID, tenantID, agentTypeID string) (*StartRecord, bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	s := reg.sessions[runID]
	if s == nil {
		return nil, false
	}
	if s.tenantID != tenantID || s.agentTypeID != agentTypeID {
		return nil, true
	}
	return s.record, true
}

// Create starts a new session for the given run. The CLI subprocess is spawned
// immediately and begins listening for messages.
func (reg *Registry) Create(ctx context.Context, cfg SessionConfig) error {
	reg.mu.Lock()
	defer reg.mu.Unlock()

	if _, exists := reg.sessions[cfg.RunID]; exists {
		return ErrSessionExists
	}
	if reg.draining.Load() {
		return ErrDraining
	}

	workDir := filepath.Join(reg.workspaces, cfg.RunID)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return fmt.Errorf("create workspace %s: %w", workDir, err)
	}

	// The session outlives the create request but stays in its trace.
	runCtx, cancel := context.WithCancel(trace.ContextWithSpanContext(context.Background(), trace.SpanContextFromContext(ctx)))

	s := &session{
		runID:        cfg.RunID,
		tenantID:     cfg.TenantID,
		agentTypeID:  cfg.AgentTypeID,
		record:       cfg.Record,
		runner:       cfg.Runner,
		runCtx:       runCtx,
		cancel:       cancel,
		done:         make(chan struct{}),
		wake:         make(chan wakeKind, 1),
		model:        cfg.Model,
		inferenceURL: cfg.InferenceURL,
		guardrails:   cfg.Guardrails,
		startedAt:    time.Now(),
	}
	s.idleTimeout.Store(int64(positiveOr(cfg.IdleTimeout, reg.idleTimeout)))
	s.triggered.Store(cfg.Triggered)
	// Registered before the runner starts. Start spawns the agent, which calls
	// back to /internal/runs/{id}/provision-sandbox, and that route answers only
	// for runs this pod hosts — so the entry has to exist before the process that
	// asks does. A failed Start takes it back out.
	reg.sessions[cfg.RunID] = s

	if err := cfg.Runner.Start(runCtx, workDir); err != nil {
		delete(reg.sessions, cfg.RunID)
		cancel()
		return fmt.Errorf("start runner: %w", err)
	}

	go reg.drain(runCtx, s, cfg, false)

	reg.logger.Info(ctx, "Session created",
		logging.Field{Key: "run_id", Value: cfg.RunID},
		logging.Field{Key: "agent_type_id", Value: cfg.AgentTypeID},
		logging.Field{Key: "tenant_id", Value: cfg.TenantID},
	)
	return nil
}

// positiveOr returns d, or fallback when d is not positive.
func positiveOr(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

// SetIdleTimeout replaces a session's idle timeout. It applies the next time the
// session goes idle; a timer already armed keeps its deadline, and a message
// disarms it anyway.
func (reg *Registry) SetIdleTimeout(runID string, d time.Duration) error {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return ErrSessionNotFound
	}
	s.idleTimeout.Store(int64(positiveOr(d, reg.idleTimeout)))
	return nil
}

// SetTriggered sets whether a run counts as started by a trigger and returns
// the previous value. A person messaging a trigger run clears it.
func (reg *Registry) SetTriggered(runID string, triggered bool) bool {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	return ok && s.triggered.Swap(triggered)
}

// lookupReady returns the session for runID. When the session's process exited
// on an interrupt and its resume is in flight, it waits for the resumed session
// to be registered, so the message does not go to the dead process. It returns
// ErrSessionNotFound if the resume failed or was abandoned, ErrResuming if the
// wait times out, and the context error if ctx ends first.
func (reg *Registry) lookupReady(ctx context.Context, runID string) (*session, error) {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return nil, ErrSessionNotFound
	}
	ch := s.handoff.Load()
	if ch == nil {
		return s, nil
	}
	timer := time.NewTimer(resumeWaitTimeout)
	defer timer.Stop()
	select {
	case <-*ch:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, ErrResuming
	}
	reg.mu.RLock()
	s, ok = reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s, nil
}

// Send delivers a user text message to an existing session.
//
// header is the sender line for the agent, or empty for none. It goes to the agent
// after any stop note and before text. The task summary is built from text alone.
func (reg *Registry) Send(ctx context.Context, runID, header, text string) error {
	s, err := reg.lookupReady(ctx, runID)
	if err != nil {
		return err
	}
	// Text the agent wrote before this message is recorded before it: kora-agents
	// records the message once this call returns, so replay keeps the live order.
	if partial := s.runner.TakeText(); partial != "" {
		if ev, err := newEvent(EventTypeTextBlock, TextBlockPayload{Content: partial}); err == nil {
			reg.pushEvent(ctx, runID, ev)
		}
	}
	toAgent := header + text
	noted := s.stoppedByUser.CompareAndSwap(true, false)
	if noted {
		toAgent = stopNote(reg.brand.ProductName()) + toAgent
	}
	if err := s.runner.Send(ctx, toAgent); err != nil {
		if noted {
			s.stoppedByUser.Store(true)
		}
		return err
	}
	select {
	case s.wake <- wakeMessage:
	default:
	}
	reg.userReplied(s)
	// The first user message is the run's task. Generate its summary once, in the
	// background, over the agent's own authorized inference path.
	s.summarizeOnce.Do(func() {
		if s.inferenceURL == "" || s.model == "" {
			return
		}
		go reg.summarizeRun(s.traceCtx(), s.runID, s.inferenceURL, s.model, text)
	})
	return nil
}

// summarizeRun generates the run's task summary and reports it to kora-agents.
// Detached and best-effort: failures are logged at WARN and never affect the run.
func (reg *Registry) summarizeRun(ctx context.Context, runID, inferenceURL, model, initialMessage string) {
	ctx, cancel := context.WithTimeout(ctx, summarizerTimeout)
	defer cancel()

	summary, err := reg.summarizer.Summarize(ctx, inferenceURL, model, initialMessage)
	if err != nil {
		reg.logger.Warn(ctx, "Run summarization failed",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return
	}
	if err := reg.notifier.SetSummary(ctx, runID, summary); err != nil {
		reg.logger.Warn(ctx, "Failed to report run summary",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// SendToolResult injects a tool result for a pending AskFollowupQuestion in an
// existing session. toolUseID must match the id from the tool_use event.
func (reg *Registry) SendToolResult(ctx context.Context, runID, toolUseID, content string) error {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return ErrSessionNotFound
	}
	if err := s.runner.SendToolResult(ctx, toolUseID, content); err != nil {
		return err
	}
	reg.userReplied(s)
	return nil
}

// Interrupt signals the CLI subprocess to stop its current in-progress turn
// without killing the session. The subprocess is expected to remain alive and
// return to its input loop, at which point the drain loop arms the idle timer.
//
// If the subprocess exits despite the signal, completeDrain treats it as an
// intentional idle transition rather than a failure.
func (reg *Registry) Interrupt(ctx context.Context, runID string) error {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return ErrSessionNotFound
	}
	s.interruptClose.Store(true)
	if err := s.runner.Interrupt(); err != nil {
		s.interruptClose.Store(false)
		if errors.Is(err, ErrNoPromptInFlight) {
			return nil
		}
		return fmt.Errorf("interrupt runner: %w", err)
	}
	reg.logger.Info(ctx, "Session interrupted",
		logging.Field{Key: "run_id", Value: runID},
	)
	return nil
}

// Close terminates a session and cleans up its resources.
func (reg *Registry) Close(ctx context.Context, runID string) error {
	reg.mu.Lock()
	s, ok := reg.sessions[runID]
	if ok {
		delete(reg.sessions, runID)
	}
	reg.mu.Unlock()

	if !ok {
		return ErrSessionNotFound
	}

	s.intentionalClose.Store(true)
	s.cancel()
	closeErr := s.runner.Close()
	<-s.done
	if closeErr != nil {
		return closeErr
	}
	reg.logger.Info(ctx, "Session closed", logging.Field{Key: "run_id", Value: runID})
	return nil
}

// Drain stops new sessions and returns when every session has ended or ctx ends.
// The pod's termination grace period caps the wait.
func (reg *Registry) Drain(ctx context.Context, poll time.Duration) {
	reg.draining.Store(true)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for reg.ActiveCount() > 0 {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CloseAll ends every session as failed. A drain that hits its deadline uses it.
func (reg *Registry) CloseAll(ctx context.Context) {
	reg.mu.RLock()
	ids := slices.Collect(maps.Keys(reg.sessions))
	for _, s := range reg.sessions {
		s.cutByShutdown.Store(true)
	}
	reg.mu.RUnlock()
	for _, id := range ids {
		if err := reg.Close(ctx, id); err != nil && !errors.Is(err, ErrSessionNotFound) {
			reg.logger.Warn(ctx, "close session at drain deadline failed",
				logging.Field{Key: "run_id", Value: id}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
}

// Draining reports whether the pod is shutting down.
func (reg *Registry) Draining() bool { return reg.draining.Load() }

// ActiveCount returns the number of currently active sessions.
func (reg *Registry) ActiveCount() int {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return len(reg.sessions)
}

// Sandbox is what kora-agents returns for a provisioned pod: where its exec
// server listens, and the token that server requires.
type Sandbox struct {
	Endpoint  string `json:"endpoint"`
	ExecToken string `json:"exec_token"`
	// CanaryHost is a host the agent may reach, probed before the sandbox is
	// handed over. Empty when the agent has none, which skips the probe.
	CanaryHost string `json:"canary_host,omitempty"`
	// Folder is the sandbox pod's UID when the node agent mounts the sandbox's
	// working folder into this pod. Empty when there is no folder to wait for.
	Folder string `json:"folder,omitempty"`
}

// ProvisionSandbox requests kora-agents to provision a sandbox pod for the
// given run, then writes the returned gRPC endpoint and exec token under
// $workspaces/{runID}/.sandbox-exec/ so kora-shell can discover both.
//
// The token goes in the run's workspace because Landlock already confines each
// agent to its own directory, putting a sibling run's token out of reach.
//
// Idempotent toward liveness: if the endpoint file already exists AND the
// sandbox at that address is still reachable, the cached value is returned
// without contacting kora-agents. If the cached endpoint is dead (the pod was
// evicted/killed, leaving a stale pointer), it is treated as a miss and a fresh
// sandbox is provisioned — otherwise callers (kora-shell) would keep dialing a
// corpse. kora-agents replaces the dead pod and returns the new endpoint.
//
// After a fresh provision, ProvisionSandbox gates on egress readiness: it probes
// outbound connectivity from inside the sandbox (via its gRPC exec server) and
// retries until a canary request to one of the agent's own allowed hosts gets an
// answer or the wait runs out. An agent with no named host skips the probe. This eliminates the first-minute window where
// connection-reset-by-peer errors from a still-warming istio-proxy / SPIRE SVID /
// egress path cause git clone to fail and agents to fall back to git-init.
func (reg *Registry) ProvisionSandbox(ctx context.Context, runID string, environment string, replace bool) (string, error) {
	// Only runs this pod hosts: loopback tells the /internal routes that the
	// caller is in this pod, not which run it belongs to.
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return "", ErrSessionNotFound
	}
	// One provision per run at a time: parallel Bash calls that all find the
	// sandbox dead then share one replacement instead of racing for several.
	s.provisionMu.Lock()
	defer s.provisionMu.Unlock()

	// A named environment or a replacement always asks kora-agents.
	if environment == "" && !replace {
		if endpoint, ok, err := reg.cachedSandbox(ctx, runID); err != nil || ok {
			return endpoint, err
		}
	}

	runDir, pathsOK := reg.runDir(runID)
	if !pathsOK {
		return "", fmt.Errorf("run id %q is not a single path segment", runID)
	}

	started := time.Now()
	reg.sandboxStatus(ctx, runID, SandboxPhaseProvisioning, started, "")
	sandbox, err := reg.provision(ctx, s, environment, replace)
	if err != nil {
		// The error names in-cluster addresses, and anyone who can read the run reads the event.
		// A refused environment choice keeps its message for the agent.
		msg := "sandbox provisioning failed"
		if errors.Is(err, ErrEnvironmentRejected) {
			msg = err.Error()
		}
		if reason := unschedulableReason(err); reason != "" {
			msg = reason
		}
		if detail := notReadyDetail(err); detail != "" {
			msg = "sandbox pod did not become ready: " + detail
		}
		reg.sandboxStatus(ctx, runID, SandboxPhaseFailed, started, msg)
		return "", err
	}

	reg.sandboxStatus(ctx, runID, SandboxPhasePodReady, started, "")

	// The agent's file tools reach the sandbox folder only once the node agent has mounted it.
	if err := reg.awaitFolderOrFail(ctx, runID, sandbox.Folder, started); err != nil {
		return "", err
	}

	// Gate on egress readiness before handing the endpoint to the agent.
	// The sandbox pod is Running (gRPC exec accepting connections) but the
	// istio-proxy sidecar, SPIRE workload SVID, and egress path can take
	// up to ~60s to fully settle. Returning before they are ready causes the
	// first git/GitHub calls to land "connection reset by peer" — the exact
	// failure that triggered orphan-branch PRs in issue #161.
	result, canaryErr := reg.awaitEgressReady(ctx, runID, sandbox)
	egressPhase, egressNote := SandboxPhaseEgressReady, ""
	switch result {
	case egressCanarySkipped:
		egressPhase, egressNote = SandboxPhaseEgressSkipped, "egress check does not apply to this agent"
	case egressCanaryTimedOut:
		egressPhase, egressNote = SandboxPhaseEgressSkipped, "egress check did not pass in time"
		reg.logger.Warn(ctx, "Egress canary did not pass within timeout — proceeding anyway",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "error", Value: canaryErr.Error()},
		)
		// Non-fatal: if the canary times out (e.g. no outbound access configured,
		// or the context was canceled), hand back the endpoint unchanged so the
		// agent can still run local-only work. The agent will retry git operations
		// on its own if they fail.
	}
	if err := writeSandboxDescriptor(runDir, sandbox); err != nil {
		reg.sandboxStatus(ctx, runID, SandboxPhaseFailed, started, "sandbox provisioning failed")
		return "", err
	}
	// Recorded only once the agent can use the sandbox, so the log never ends
	// on a success phase for a provision that failed.
	reg.sandboxStatus(ctx, runID, egressPhase, started, egressNote)
	reg.rememberSandbox(runID, sandbox)
	return sandbox.Endpoint, nil
}

// cachedSandbox returns the run's sandbox from its descriptor when that sandbox
// still answers, after its folder is mounted. ok is false when there is none.
func (reg *Registry) cachedSandbox(ctx context.Context, runID string) (string, bool, error) {
	disk, ok := reg.sandboxFromDisk(runID)
	if !ok {
		return "", false, nil
	}
	if !endpointAlive(disk.Endpoint) {
		reg.logger.Warn(ctx, "Cached sandbox endpoint is dead, re-provisioning",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "endpoint", Value: disk.Endpoint},
		)
		return "", false, nil
	}
	// After a restart of this pod the node agent mounts the folder again. Wait for it.
	if disk.Folder != "" {
		if _, err := reg.awaitSandboxFolder(ctx, runID, disk.Folder); err != nil {
			return "", false, err
		}
	}
	reg.logger.Info(ctx, "Sandbox endpoint cache hit",
		logging.Field{Key: "run_id", Value: runID},
		logging.Field{Key: "endpoint", Value: disk.Endpoint},
	)
	reg.rememberSandbox(runID, disk)
	return disk.Endpoint, true, nil
}

// ListEnvironments returns kora-agents' list of the environments the run's agent may use.
func (reg *Registry) ListEnvironments(ctx context.Context, runID string) (json.RawMessage, error) {
	reg.mu.RLock()
	_, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if !ok {
		return nil, ErrSessionNotFound
	}
	return reg.notifier.ListEnvironments(ctx, runID)
}

// writeSandboxDescriptor writes the exec token, then the endpoint: kora-shell
// keys off the endpoint, so it never sees one whose token is still missing.
//
// The files are written through an os.Root on the run's workspace. The run can
// write its descriptor folder, and a symlink it plants there that leads out of
// its workspace is refused, so this pod's writes never land in another run.
func writeSandboxDescriptor(runDir string, sandbox Sandbox) error {
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return fmt.Errorf("create run workspace: %w", err)
	}
	root, err := os.OpenRoot(runDir)
	if err != nil {
		return fmt.Errorf("open run workspace: %w", err)
	}
	defer root.Close()
	if err := root.MkdirAll(runfs.ExecDir, 0o700); err != nil {
		return fmt.Errorf("create sandbox dir: %w", err)
	}
	if err := root.WriteFile(filepath.Join(runfs.ExecDir, runfs.ExecTokenFile), []byte(sandbox.ExecToken), 0o600); err != nil {
		return fmt.Errorf("write exec token: %w", err)
	}
	if err := root.WriteFile(filepath.Join(runfs.ExecDir, runfs.EndpointFile), []byte(sandbox.Endpoint), 0o600); err != nil {
		return fmt.Errorf("write endpoint: %w", err)
	}
	// The folder's sandbox pod UID, so a restarted session-manager can wait for its mount.
	folderFile := filepath.Join(runfs.ExecDir, runfs.FolderFile)
	if sandbox.Folder == "" {
		if err := root.Remove(folderFile); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove sandbox folder record: %w", err)
		}
		return nil
	}
	if err := root.WriteFile(folderFile, []byte(sandbox.Folder), 0o600); err != nil {
		return fmt.Errorf("write sandbox folder record: %w", err)
	}
	return nil
}

// sandboxStatus reports a provisioning phase to kora-agents. Best-effort, and
// detached from ctx so a caller that gave up still leaves the phase recorded.
func (reg *Registry) sandboxStatus(ctx context.Context, runID, phase string, started time.Time, message string) {
	ev, err := newEvent(EventTypeSandboxStatus, SandboxStatusPayload{
		Phase:     phase,
		ElapsedMs: time.Since(started).Milliseconds(),
		Message:   message,
	})
	if err != nil {
		return
	}
	reg.pushEvent(context.WithoutCancel(ctx), runID, ev)
}

// provision gets a sandbox from kora-agents. The request retries within the
// guardrail, and a final failure marks the sandbox lost.
//
// The retries outlive the caller: Claude Code kills a Bash call after its own
// timeout, and the outcome must still be recorded.
func (reg *Registry) provision(ctx context.Context, s *session, environment string, replace bool) (Sandbox, error) {
	if s.sandboxLost.Load() {
		return Sandbox{}, ErrSandboxLost
	}
	epoch := s.sandboxEpoch.Load()
	runCtx := s.runCtx
	if runCtx == nil {
		runCtx = context.Background()
	}
	sandbox, attempts, err := reg.provisionWithRetry(runCtx, s, environment, replace)
	if err == nil {
		return sandbox, nil
	}
	// A closed or replaced session is not evidence the sandbox is gone. A
	// refused environment choice leaves the sandbox as it was.
	if runCtx.Err() != nil || errors.Is(err, ErrEnvironmentRejected) {
		return Sandbox{}, err
	}
	if !reg.markSandboxLost(context.WithoutCancel(ctx), s, attempts, sandboxLostCause(err), epoch) {
		return Sandbox{}, err
	}
	return Sandbox{}, fmt.Errorf("%w: %w", ErrSandboxLost, err)
}

// rememberSandbox records the run's descriptor on its session.
func (reg *Registry) rememberSandbox(runID string, sandbox Sandbox) {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if ok {
		s.sandbox.Store(sandbox)
	}
}

// Sandbox returns the run's sandbox descriptor and whether it has one. The
// session answers first, so an agent deleting its workspace copy cannot make
// its run look like it never had one.
//
// kora-agents answers when this pod's memory does not, which is the case after
// a restart. Reading the run's workspace instead would answer nothing: that is
// the same file kora-shell has already failed to find, since it only asks when
// its own copy is missing. kora-agents holds the sandbox pod, which outlives
// both this pod's memory and anything the agent can delete.
//
// A miss in both places reports no sandbox, the answer for a run that never
// asked for one.
func (reg *Registry) Sandbox(ctx context.Context, runID string) (Sandbox, bool, error) {
	reg.mu.RLock()
	s, ok := reg.sessions[runID]
	reg.mu.RUnlock()
	if ok {
		if sandbox, loaded := s.sandbox.Load().(Sandbox); loaded {
			return sandbox, true, nil
		}
	}

	// The error is returned rather than folded into found=false. "No sandbox"
	// tells the agent to provision one, which it may already have.
	sandbox, found, err := reg.notifier.GetSandbox(ctx, runID)
	if err != nil {
		return Sandbox{}, false, fmt.Errorf("look up sandbox: %w", err)
	}
	if !found {
		return Sandbox{}, false, nil
	}
	// Not cached: rememberSandbox stores through an existing session, and this
	// path runs when there is none. A registry-level cache would need its own
	// eviction, for a 2ms call on the rare command whose descriptor is gone.
	return sandbox, true, nil
}

// runDir returns the run's workspace directory, where its sandbox descriptor
// lives. ok is false for a run ID that is not a single path segment.
func (reg *Registry) runDir(runID string) (string, bool) {
	if !runfs.IsRunID(runID) {
		return "", false
	}
	return filepath.Join(reg.workspaces, runID), true
}

// sandboxFromDisk reads the run's sandbox descriptor out of its workspace.
// Both halves or neither: an endpoint without its token cannot be used, and a
// half-written descriptor must not read as a usable sandbox.
func (reg *Registry) sandboxFromDisk(runID string) (Sandbox, bool) {
	dir, ok := reg.runDir(runID)
	if !ok {
		return Sandbox{}, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Sandbox{}, false
	}
	defer root.Close()
	read := func(file string) string { return readTrimmedIn(root, filepath.Join(runfs.ExecDir, file)) }
	endpoint, token := read(runfs.EndpointFile), read(runfs.ExecTokenFile)
	if endpoint == "" || token == "" {
		return Sandbox{}, false
	}
	return Sandbox{Endpoint: endpoint, ExecToken: token, Folder: read(runfs.FolderFile)}, true
}

// readTrimmedIn returns the trimmed contents of a file under root, or empty if it
// cannot be read. A symlink out of root reads as empty.
func readTrimmedIn(root *os.Root, name string) string {
	data, err := root.ReadFile(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// awaitEgressReady polls outbound connectivity from inside the sandbox by running
// a canary curl command via the sandbox gRPC exec server. It retries on any
// non-zero exit or exec error until the command succeeds (exit 0) or
// egressCanaryMaxWait elapses. The canary is bounded by a sub-context so
// individual probes don't outlive the overall wait budget.
func (reg *Registry) awaitEgressReady(ctx context.Context, runID string, sandbox Sandbox) (egressCanaryResult, error) {
	return reg.awaitEgressReadyWithInterval(ctx, runID, sandbox, egressCanaryInterval, egressCanaryMaxWait)
}

// awaitEgressReadyWithInterval is the testable core of awaitEgressReady.
// interval controls how long to wait between probe attempts; maxWait caps the
// total wait. Tests pass short values to avoid slow tests.
func (reg *Registry) awaitEgressReadyWithInterval(ctx context.Context, runID string, sandbox Sandbox, interval, maxWait time.Duration) (egressCanaryResult, error) {
	if !canaryHostPattern.MatchString(sandbox.CanaryHost) {
		reg.logger.Info(ctx, "Sandbox egress canary skipped: no probeable host for this agent",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "canary_host", Value: sandbox.CanaryHost},
		)
		return egressCanarySkipped, nil
	}
	command := egressCanaryCommand(sandbox.CanaryHost)
	deadline := time.Now().Add(maxWait)
	canaryCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	attempt := 0
	for {
		attempt++
		ok, execErr := reg.sandboxExec(canaryCtx, sandbox, command)
		if execErr == nil && ok {
			reg.logger.Info(ctx, "Sandbox egress canary passed",
				logging.Field{Key: "run_id", Value: runID},
				logging.Field{Key: "canary_host", Value: sandbox.CanaryHost},
				logging.Field{Key: "attempt", Value: attempt},
			)
			return egressCanaryPassed, nil
		}

		msg := "non-zero exit"
		if execErr != nil {
			msg = execErr.Error()
		}
		reg.logger.Info(ctx, "Sandbox egress canary pending — retrying",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "attempt", Value: attempt},
			logging.Field{Key: "reason", Value: msg},
		)

		select {
		case <-canaryCtx.Done():
			return egressCanaryTimedOut, fmt.Errorf("egress canary timed out after %d attempt(s): %w", attempt, canaryCtx.Err())
		case <-time.After(interval):
		}
	}
}

// sandboxExec dials the sandbox gRPC exec server, runs the given shell command,
// and returns (true, nil) when the command exits 0. A non-zero exit returns
// (false, nil); an infrastructure error (dial/stream) returns (false, err).
func (reg *Registry) sandboxExec(ctx context.Context, sandbox Sandbox, command string) (bool, error) {
	conn, err := grpc.NewClient(sandbox.Endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		return false, fmt.Errorf("dial sandbox %s: %w", sandbox.Endpoint, err)
	}
	defer conn.Close() //nolint:errcheck

	client := execpb.NewExecServiceClient(conn)
	stream, err := client.Execute(execauth.WithToken(ctx, sandbox.ExecToken), &execpb.ExecuteRequest{Command: command})
	if err != nil {
		return false, fmt.Errorf("execute canary: %w", err)
	}

	exitCode := 0
	for {
		resp, recvErr := stream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			return false, fmt.Errorf("recv canary: %w", recvErr)
		}
		if ec, ok := resp.Output.(*execpb.ExecuteResponse_ExitCode); ok {
			exitCode = int(ec.ExitCode)
		}
	}
	return exitCode == 0, nil
}

// endpointAlive reports whether a "host:port" sandbox endpoint accepts a TCP
// connection within sandboxLivenessTimeout. A successful connect means the
// sandbox pod is up and its gRPC exec server is listening; a failure means the
// pod is gone/unreachable and the endpoint should not be reused.
func endpointAlive(endpoint string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), sandboxLivenessTimeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// drain reads events from a session's runner, persists durable events to the DB,
// pushes all events to kora-agents for live SSE fan-out, and manages the idle
// timeout that closes the session after inactivity.
//
// Durable events (message_complete, tool_use, tool_result) → DB + push.
// Ephemeral events (text_delta, thinking_delta, message_stop) → push only.
//
// After message_stop, an idle timer is armed. Any subsequent event from the
// runner cancels it (new turn started). If the timer fires, the session is
// closed and the run is marked completed.
//
// Runs in its own goroutine; ctx is the session-scoped context. startIdle arms
// the idle timer at once, for a session resumed after an interrupt, whose run
// the caller has already moved to idle.
func (reg *Registry) drain(ctx context.Context, s *session, cfg SessionConfig, startIdle bool) {
	defer func() {
		reg.completeDrain(s, cfg)
	}()

	var idleTimerC <-chan time.Time // nil = no timer armed (blocks in select)
	var idleTimer *time.Timer

	idleTimeout := func() time.Duration { return time.Duration(s.idleTimeout.Load()) }
	startTimer := func() {
		if idleTimer != nil {
			idleTimer.Stop()
		}
		idleTimer = time.NewTimer(idleTimeout())
		idleTimerC = idleTimer.C
		s.isIdle.Store(true)
	}
	if startIdle {
		startTimer()
		reg.logger.Info(ctx, "Session idle timer armed",
			logging.Field{Key: "run_id", Value: cfg.RunID},
			logging.Field{Key: "idle_timeout", Value: idleTimeout().String()},
		)
	}
	armIdle := func() {
		startTimer()
		if err := reg.notifier.IdleRun(ctx, cfg.RunID); err != nil {
			reg.logger.Warn(ctx, "Failed to transition run to idle",
				logging.Field{Key: "run_id", Value: cfg.RunID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
		reg.logger.Info(ctx, "Session idle timer armed",
			logging.Field{Key: "run_id", Value: cfg.RunID},
			logging.Field{Key: "idle_timeout", Value: idleTimeout().String()},
		)
	}
	disarmIdle := func() {
		if idleTimer != nil {
			// Timer was running — a new turn has started; log once per resumption.
			idleTimer.Stop()
			idleTimer = nil
			idleTimerC = nil
			if s.isIdle.Load() {
				s.isIdle.Store(false)
				if err := reg.notifier.ActivateRun(ctx, cfg.RunID); err != nil {
					reg.logger.Warn(ctx, "Failed to transition run to active",
						logging.Field{Key: "run_id", Value: cfg.RunID},
						logging.Field{Key: "error", Value: err.Error()},
					)
				}
			}
			reg.logger.Info(ctx, "Session new turn started",
				logging.Field{Key: "run_id", Value: cfg.RunID},
			)
		}
	}

	go reg.watchWork(ctx, s)

	events := s.runner.Events()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}

			s.noteStop(ev.Type)
			switch {
			case reg.turnEnds(ctx, s, ev):
				armIdle()
			case !isStatusEvent(ev.Type):
				disarmIdle()
			}

			// A budget_exhausted run_error marks the session so teardown
			// transitions the run to budget_exhausted instead of failed —
			// and closes the session immediately: every further LLM call for
			// this run will be rejected, so idling would strand the run. When
			// the subprocess exits on its own after a budget error this just
			// accelerates the same teardown.
			if isBudgetExhausted(ev) {
				s.budgetExhausted.Store(true)
				reg.pushEvent(ctx, cfg.RunID, ev)
				reg.logger.Info(ctx, "Session budget exhausted — closing",
					logging.Field{Key: "run_id", Value: cfg.RunID},
				)
				s.cancel()
				_ = s.runner.Close()
				return
			}

			reg.pushEvent(ctx, cfg.RunID, s.labelGuardStop(ev))
			reg.applyLoopGuard(ctx, s, ev)

		case kind := <-s.wake:
			handleWake(kind, armIdle, disarmIdle)

		case <-idleTimerC:
			reg.logger.Info(ctx, "Session idle timeout — closing",
				logging.Field{Key: "run_id", Value: cfg.RunID},
				logging.Field{Key: "idle_timeout", Value: idleTimeout().String()},
			)
			s.intentionalClose.Store(true)
			s.cancel()
			_ = s.runner.Close()
			return
		}
	}
}

// traceCtx carries the session's trace without its cancellation, for work that outlives the session.
func (s *session) traceCtx() context.Context {
	if s.runCtx == nil {
		return context.Background()
	}
	return context.WithoutCancel(s.runCtx)
}

// endedFailed reports whether the run of a session that ended failed: it was not
// closed on purpose, or a pod drain cut it off.
func (s *session) endedFailed() bool {
	return !s.intentionalClose.Load() || s.cutByShutdown.Load()
}

// completeDrain removes the session from the registry, notifies kora-agents of
// the final run state, and closes the done channel. Called from the drain defer.
func (reg *Registry) completeDrain(s *session, cfg SessionConfig) {
	bgCtx := s.traceCtx()
	// The process is gone: stop work still bound to this session, such as a
	// sandbox retry, before a resumed session takes over or the run ends.
	s.cancel()
	// Close waits on the adapter process, so a crashed or killed harness does
	// not stay a zombie. Close is idempotent, so the explicit Close path is safe.
	_ = s.runner.Close()

	// Interrupt: subprocess exited after an interrupt. Immediately resume the
	// session in a new process so the next message reaches a warm one. Run transitions to idle.
	//
	// s stays registered until the resumed session is swapped in (or we give up), so
	// a concurrent Close() always finds a session to claim. Otherwise Close could land
	// in the gap between removing s and re-registering newS, return ErrSessionNotFound,
	// and leave the freshly-started runner untracked and never terminated.
	if handoff, resume := reg.beginResume(s); resume {
		// Idle is reported before the resumed session starts: a message it takes
		// right away must find its activation after this, not before.
		if err := reg.notifier.IdleRun(bgCtx, cfg.RunID); err != nil {
			reg.logger.Warn(bgCtx, "Failed to idle run after interrupt",
				logging.Field{Key: "run_id", Value: cfg.RunID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
		resumed := false
		sessionID := s.runner.SessionID()
		if sessionID == "" {
			reg.logger.Info(bgCtx, "Session interrupted before init — falling back to idle",
				logging.Field{Key: "run_id", Value: cfg.RunID},
			)
		} else {
			newRunner := s.runner.NewResumeRunner()
			newCtx, newCancel := context.WithCancel(s.traceCtx())
			workDir := filepath.Join(reg.workspaces, s.runID)
			if startErr := newRunner.Start(newCtx, workDir); startErr != nil {
				newCancel()
				reg.logger.Error(bgCtx, "Failed to restart session after interrupt — falling back to idle",
					logging.Field{Key: "run_id", Value: cfg.RunID},
					logging.Field{Key: "error", Value: startErr.Error()},
				)
			} else {
				newS := &session{
					runID: s.runID, tenantID: s.tenantID, agentTypeID: s.agentTypeID, record: s.record,
					runner: newRunner, startedAt: s.startedAt, runCtx: newCtx, cancel: newCancel,
					done: make(chan struct{}), wake: make(chan wakeKind, 1),
				}
				newS.idleTimeout.Store(s.idleTimeout.Load())
				newS.triggered.Store(s.triggered.Load())
				newS.isIdle.Store(true)
				newS.stoppedByUser.Store(true)
				carrySandboxState(s, newS)
				// Swap only if s is still the registered session. If a concurrent
				// Close() already claimed it, abandon the new runner so it is not
				// leaked as an untracked process.
				reg.mu.Lock()
				if reg.sessions[s.runID] == s {
					// Under the lock CloseAll flags either s, copied here, or newS.
					newS.cutByShutdown.Store(s.cutByShutdown.Load())
					reg.sessions[s.runID] = newS
					reg.mu.Unlock()
					go reg.drain(newCtx, newS, cfg, true)
					resumed = true
					reg.logger.Info(bgCtx, "Session restarted after interrupt — now idle",
						logging.Field{Key: "run_id", Value: cfg.RunID},
						logging.Field{Key: "session_id", Value: sessionID},
					)
				} else {
					reg.mu.Unlock()
					newCancel()
					_ = newRunner.Close()
					reg.logger.Info(bgCtx, "Resume abandoned — session closed concurrently",
						logging.Field{Key: "run_id", Value: cfg.RunID},
					)
				}
			}
		}
		// If we did not hand off to a resumed session, remove s ourselves (no-op if a
		// concurrent Close already removed it).
		if !resumed {
			reg.mu.Lock()
			if reg.sessions[s.runID] == s {
				delete(reg.sessions, s.runID)
			}
			reg.mu.Unlock()
		}
		close(handoff)
		close(s.done)
		return
	}

	// Normal/failed teardown: remove s from the registry before notifying.
	reg.mu.Lock()
	if reg.sessions[s.runID] == s {
		delete(reg.sessions, s.runID)
	}
	reg.mu.Unlock()

	failed := s.endedFailed()
	budgetExhausted := failed && s.budgetExhausted.Load()
	reg.logger.Info(bgCtx, "Session drain complete",
		logging.Field{Key: "run_id", Value: cfg.RunID},
		logging.Field{Key: "failed", Value: failed},
		logging.Field{Key: "budget_exhausted", Value: budgetExhausted},
	)
	if failed && !budgetExhausted {
		reg.reportFailure(bgCtx, s)
	}
	fromState := "active"
	if s.isIdle.Load() {
		fromState = "idle"
	}
	var notifyErr error
	if budgetExhausted {
		notifyErr = reg.notifier.ExhaustRun(bgCtx, cfg.RunID, fromState)
	} else {
		notifyErr = reg.notifier.CompleteRun(bgCtx, cfg.RunID, fromState, failed)
	}
	if notifyErr != nil {
		reg.logger.Warn(bgCtx, "Failed to notify run completion",
			logging.Field{Key: "run_id", Value: cfg.RunID},
			logging.Field{Key: "failed", Value: failed},
			logging.Field{Key: "error", Value: notifyErr.Error()},
		)
	}
	close(s.done)
}

// beginResume reports whether an interrupted session resumes, and sets the handoff
// its senders wait on. It holds reg.mu so the pressure monitor either fails s
// first, and the run ends failed, or sees the handoff and leaves s to its resume.
func (reg *Registry) beginResume(s *session) (chan struct{}, bool) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if !s.interruptClose.Load() || s.failure.Load() != nil {
		return nil, false
	}
	handoff := make(chan struct{})
	s.handoff.Store(&handoff)
	return handoff, true
}

// pushEvent hands one event to kora-agents. Everything is pushed, including
// events no subscriber sees: kora-agents decides what to record and what to
// fan out.
func (reg *Registry) pushEvent(ctx context.Context, runID string, ev Event) {
	if err := reg.notifier.Notify(ctx, runID, ev); err != nil {
		reg.logger.Warn(ctx, "Failed to push event to kora-agents",
			logging.Field{Key: "run_id", Value: runID},
			logging.Field{Key: "event_type", Value: string(ev.Type)},
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
}

// emitRunError reports a run_error event to kora-agents, which persists it.
func (reg *Registry) emitRunError(ctx context.Context, runID, code, message string) {
	ev, err := newEvent(EventTypeRunError, RunErrorPayload{Code: code, Message: message})
	if err != nil {
		return
	}
	reg.pushEvent(ctx, runID, ev)
}

// isDurableEvent returns true for events kora-agents records in run_events.
// Used here to pick a delivery timeout, and by the OpenCode runner to filter a
// replayed transcript. internal/agents/pubsub.go holds the authoritative copy.
func isDurableEvent(t EventType) bool {
	switch t {
	case EventTypeMessageComplete, EventTypeTextBlock, EventTypeToolUse, EventTypeToolResult, EventTypeRunError,
		EventTypeAPIRetry, EventTypeSandboxStatus, EventTypeTurnStopped, EventTypeGuardrailWarning:
		return true
	}
	return false
}

// noteStop records a user stop. The next message tells the model the user
// stopped it. A runtime that survives a stop (Codex turn/interrupt, ACP
// session/cancel) ends the stopped turn with message_stop, so the session goes
// on without the restart an exited process needs.
func (s *session) noteStop(t EventType) {
	switch t {
	case EventTypeTurnStopped:
		s.stoppedByUser.Store(true)
	case EventTypeMessageStop:
		s.interruptClose.Store(false)
	}
}

// workReporter is implemented by runners that can tell whether the agent has
// subagents or background tasks in flight.
type workReporter interface {
	// InFlightWork is the number of subagents and background tasks still running.
	InFlightWork() int
	// WorkChanged signals, without blocking the runner, that the count changed.
	WorkChanged() <-chan struct{}
}

// wakeKind says why drain was woken outside the event stream.
type wakeKind int

const (
	// wakeMessage: a message was sent, so the turn it starts stops the idle timer.
	wakeMessage wakeKind = iota
	// wakeRearm: the work that held the session active has ended and the agent
	// has not started a new turn, so the session is idle after all.
	wakeRearm
)

// handleWake acts on a wake: a message disarms the idle timer, a rearm arms it.
func handleWake(kind wakeKind, armIdle, disarmIdle func()) {
	if kind == wakeRearm {
		armIdle()
		return
	}
	disarmIdle()
}

// workIdleGrace is how long the agent gets to start a new turn after its last
// subagent or background task ends. It normally does at once, to read the result.
const workIdleGrace = 10 * time.Second

// watchWork arms the idle timer for a session held active by work in flight once
// that work has ended and the agent has not started a turn within the grace. A
// runner that does not report work has nothing to watch.
func (reg *Registry) watchWork(ctx context.Context, s *session) {
	r, ok := s.runner.(workReporter)
	if !ok {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.WorkChanged():
		}
		if !s.held.Load() || r.InFlightWork() > 0 {
			continue
		}
		seen := s.activity.Load()
		select {
		case <-ctx.Done():
			return
		case <-time.After(reg.workGrace):
		}
		if s.held.Load() && r.InFlightWork() == 0 && s.activity.Load() == seen {
			select {
			case s.wake <- wakeRearm:
			default:
			}
		}
	}
}

// holdForWork reports whether the agent ended its turn with subagents or
// background tasks still running. They will wake it, so the run stays active
// until they end.
func (reg *Registry) holdForWork(ctx context.Context, s *session) bool {
	n := s.workInFlight()
	reg.logger.Debug(ctx, "Turn end work check",
		logging.Field{Key: "run_id", Value: s.runID},
		logging.Field{Key: "in_flight", Value: n},
	)
	if n > 0 {
		reg.logger.Info(ctx, "Turn ended with work in flight, staying active",
			logging.Field{Key: "run_id", Value: s.runID},
			logging.Field{Key: "in_flight", Value: n},
		)
	}
	return n > 0
}

// workInFlight is how many subagents or background tasks the agent still has
// running. A runner that cannot tell reports none.
func (s *session) workInFlight() int {
	if r, ok := s.runner.(workReporter); ok {
		return r.InFlightWork()
	}
	return 0
}

// isBudgetExhausted reports a run_error for a run whose budget ceiling was met.
func isBudgetExhausted(ev Event) bool {
	if ev.Type != EventTypeRunError {
		return false
	}
	var p RunErrorPayload
	return json.Unmarshal(ev.Payload, &p) == nil && p.Code == events.RunErrorBudgetExhausted
}

// isStatusEvent reports events that describe the run without being turn
// activity. They leave idle state alone: a background tool's heartbeat
// arriving after message_stop must not reopen the turn.
func isStatusEvent(t EventType) bool {
	switch t {
	case EventTypeAPIRetry, EventTypeToolProgress:
		return true
	}
	return false
}
