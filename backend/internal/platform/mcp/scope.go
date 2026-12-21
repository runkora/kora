package mcp

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// scopeAction is the verb every MCP tool scope ends in.
const scopeAction = "use"

// ErrMalformedToolScope is returned for a string that is not an mcp:<segment>...:use scope.
var ErrMalformedToolScope = errors.New("malformed MCP tool scope")

// nonSegmentChars matches any character not allowed in a scope path segment.
var nonSegmentChars = regexp.MustCompile(`[^a-z0-9_-]`)

// NormalizeSegment lowercases a scope path segment and replaces any character
// outside [a-z0-9_-] with "-". An empty result defaults to "_" so a scope path
// never has an empty segment. The lower-case vocabulary form is canonical.
func NormalizeSegment(s string) string {
	out := nonSegmentChars.ReplaceAllString(strings.ToLower(s), "-")
	if out == "" {
		return "_"
	}
	return out
}

// ToolScopePath splits a tool name on "." and returns the full scope path
// [server, seg1, ...] with each segment normalised.
func ToolScopePath(server, toolName string) []string {
	parts := strings.Split(toolName, ".")
	path := make([]string, 0, len(parts)+1)
	path = append(path, NormalizeSegment(server))
	for _, p := range parts {
		path = append(path, NormalizeSegment(p))
	}
	return path
}

// NormalizeToolScope returns the vocabulary form of an MCP tool scope
// (mcp:<seg>[:<seg>...]:use). The body is split on ":" and then on ".", so the
// dotted wire name (mcp:kora:agents.create:use) and the colon path
// (mcp:kora:agents:create:use) give the same result. Each part is normalised
// with NormalizeSegment and the parts are rejoined with ":".
func NormalizeToolScope(scope string) (string, error) {
	rest, ok := strings.CutPrefix(scope, "mcp:")
	if !ok {
		return "", fmt.Errorf("%w %q: want mcp:<server>:<tool>:use", ErrMalformedToolScope, scope)
	}
	body, ok := strings.CutSuffix(rest, ":"+scopeAction)
	if !ok || body == "" {
		return "", fmt.Errorf("%w %q: want mcp:<server>:<tool>:use", ErrMalformedToolScope, scope)
	}
	var parts []string
	for _, seg := range strings.Split(body, ":") {
		for _, p := range strings.Split(seg, ".") {
			parts = append(parts, NormalizeSegment(p))
		}
	}
	return "mcp:" + strings.Join(parts, ":") + ":" + scopeAction, nil
}
