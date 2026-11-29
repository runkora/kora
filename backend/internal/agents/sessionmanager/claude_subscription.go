package sessionmanager

import (
	"os"
	"strings"
)

// Claude subscription mode, for local development only: Claude Code runs
// authenticate with the developer's own subscription token and call Anthropic
// directly, bypassing the inference gateway. kora-agents mounts the token only
// when the chart's agents.claudeSubscription is enabled.
// See docs/adr/2026-11-12-local-claude-subscription.md.

// claudeOAuthTokenEnv is the long-lived token `claude setup-token` prints.
const claudeOAuthTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// claudeGatewayEnv points Claude Code at the inference gateway. Claude Code
// ranks ANTHROPIC_AUTH_TOKEN and ANTHROPIC_API_KEY above CLAUDE_CODE_OAUTH_TOKEN,
// so they must be gone for the subscription token to apply.
var claudeGatewayEnv = []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}

// TakeClaudeSubscriptionToken returns the Claude subscription token from the
// process environment. When there is one, it also removes the token and
// claudeGatewayEnv from the environment every agent subprocess inherits, so:
//   - only a Claude Code run gets the token back, through its own environment;
//   - no Claude Code run is pointed at the gateway, which must never see the token.
//
// Call it once at startup, before any run starts.
func TakeClaudeSubscriptionToken() string {
	token := strings.TrimSpace(os.Getenv(claudeOAuthTokenEnv))
	if token == "" {
		return ""
	}
	for _, key := range append([]string{claudeOAuthTokenEnv}, claudeGatewayEnv...) {
		_ = os.Unsetenv(key)
	}
	return token
}

// claudeSubscriptionModel maps a gateway catalog model id, such as
// "gitops/sonnet" or "bedrock:us/us.anthropic.claude-opus-5-5", to the Claude
// Code alias for its family. Empty leaves the choice to the account's default.
func claudeSubscriptionModel(model string) string {
	m := strings.ToLower(model)
	for _, alias := range []string{"opus", "sonnet", "haiku"} {
		if strings.Contains(m, alias) {
			return alias
		}
	}
	return ""
}
