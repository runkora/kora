package sessionmanager

import (
	"encoding/json"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	"github.com/runkora/kora/backend/internal/platform/events"
)

// acpProfile is everything that differs between ACP harnesses, so a new harness
// is a profile and not a new parser.
type acpProfile interface {
	// Command is the adapter binary and its arguments, before the sandbox wrapper.
	Command(workDir string) (binary string, args []string)
	// Prepare writes the run's config files and returns environment entries
	// applied over the process environment.
	Prepare(workDir string) (env []string, err error)
	// ClientCapabilities are clientCapabilities keys the harness declares at
	// initialize on top of the runner's own, such as subagents for Codex.
	ClientCapabilities() map[string]any
	// SessionParams are sent on session/new, session/resume and session/load.
	SessionParams(workDir string) acpSessionParams
	// ClassifyError is how a finished turn ends: a run_error code, or none when
	// the turn carries no error the profile recognizes.
	ClassifyError(turn acpTurnEnd) acpTurnVerdict
	// IsQuestion marks a permission request as a question for the human,
	// answered through SendToolResult instead of auto-allowed.
	IsQuestion(tool acp.ToolCallUpdate) bool
	// AdapterSignal reads provider retries, background work and the end of the
	// agent's own turn from an adapter message.
	AdapterSignal(msg acpAdapterMessage) acpSignal
	// ToolView is kora's name, input and result for a tool call, given what its
	// updates carried so far and the latest update u. It runs once per update.
	ToolView(c *acpToolCall, u acp.ToolCallUpdate) acpToolView
}

// acpToolView is a tool call as kora records it. Output and IsError matter once
// the call has ended.
type acpToolView struct {
	SkillLoad *SkillLoad
	Name      string
	Input     any
	Output    string
	IsError   bool
	// Streaming marks input that is still arriving: tool_use waits for an
	// update without it, or for the call to run.
	Streaming bool
}

// acpDefaultToolView names the call by its first title (or Claude's tool name),
// records its latest input and reads the result from rawOutput or the content
// blocks. Profiles whose adapter needs nothing else use it.
func acpDefaultToolView(c *acpToolCall, u acp.ToolCallUpdate) acpToolView {
	out, failed := acpToolOutput(acpContent(u), acpRaw(u.RawOutput))
	return acpToolView{Name: c.toolName(), Input: c.input, Output: out, IsError: failed}
}

// acpSessionParams is what a profile contributes to the ACP session.
type acpSessionParams struct {
	CWD        string
	MCPServers []acp.McpServer
	Meta       map[string]any
	// AdditionalDirectories are extra roots the harness reads, such as the run's skills root.
	AdditionalDirectories []string
	// Mode is set with session/set_config_option after the session opens; Start
	// fails if the adapter refuses it.
	Mode string
	// OwnTurns marks an adapter that takes turns with no prompt open and ends
	// them through AdapterSignal.TurnEnded. Other adapters' late updates start no turn.
	OwnTurns bool
}

// acpAdapterMessage is an extension notification or a session_info_update: the
// adapter-specific signals outside the mapped session/update variants.
type acpAdapterMessage struct {
	Method string
	Params json.RawMessage
}

// acpTurnEnd is what ClassifyError sees of a finished turn. RPCErr is nil and
// StopReason empty when they do not apply.
type acpTurnEnd struct {
	StopReason acp.StopReason
	RPCErr     *acp.RequestError
	Messages   []acpAdapterMessage
	// Text is the reply text still buffered. HadText is set when the turn
	// recorded text earlier, before a tool call or through TakeText.
	Text    string
	HadText bool
}

// acpTurnVerdict is how a profile ends a turn. The zero value lets the response decide.
type acpTurnVerdict struct {
	// Code is the run_error code, empty when the profile recognizes no error.
	Code string
	// Message replaces the runner's run_error message when set.
	Message string
	// Complete ends the turn as a finished one whatever the response said.
	Complete bool
	// Text replaces the buffered reply text when set, for text the adapter
	// added that is not the agent's.
	Text *string
}

// acpSignal is what a profile reads from one adapter message.
type acpSignal struct {
	Retry *APIRetryPayload
	// InFlightWork is the number of background tasks running, nil when the
	// message does not report it.
	InFlightWork *int
	// TurnEnded marks the end of a turn the agent took on its own, such as
	// after a background task finished. It ends the turn when no prompt is open.
	TurnEnded bool
	// Tasks lists the background tasks of an InFlightWork report as
	// "id:type" pairs, for the debug log.
	Tasks string
	// Malformed describes a raw adapter message the profile could not decode.
	Malformed string
}

// acpRuntimeServer declares kora-runtime-mcp, the stdio server the agent
// provisions its sandbox through.
func acpRuntimeServer(sessionManagerURL, runID string) acp.McpServer {
	return acp.McpServer{Stdio: &acp.McpServerStdio{
		Name:    "runtime",
		Command: "kora-runtime-mcp",
		Args:    []string{},
		Env: []acp.EnvVariable{
			{Name: "KORA_SESSION_MANAGER_URL", Value: sessionManagerURL},
			{Name: "KORA_RUN_ID", Value: runID},
		},
	}}
}

// acpGatewayServers declares one HTTP server per MCP server the agent holds
// tool grants on. The identity-proxy sidecar injects the platform token on the
// way out (docs/adr/2026-06-29-mcp-tool-gateway.md).
func acpGatewayServers(gatewayURL string, names []string) []acp.McpServer {
	servers := []acp.McpServer{}
	if url := strings.TrimRight(gatewayURL, "/"); url != "" {
		for _, name := range names {
			servers = append(servers, acp.McpServer{Http: &acp.McpServerHttpInline{
				Type: "http", Name: name, Url: url + "/v1/mcp/" + name, Headers: []acp.HttpHeader{},
			}})
		}
	}
	return servers
}

// acpDefaultErrorCode is the run_error code when the profile has no better one.
const acpDefaultErrorCode = events.RunErrorRunnerError

// acpPromptPrefixer is implemented by a profile whose harness takes the agent's
// system prompt as a leading text block of the session's first prompt.
type acpPromptPrefixer interface {
	PromptPrefix() string
}
