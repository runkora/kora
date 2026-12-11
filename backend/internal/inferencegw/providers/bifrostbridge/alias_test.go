package bifrostbridge

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var wireName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func toolRequest(names ...string) map[string]any {
	var tools, uses []any
	for i, name := range names {
		tools = append(tools, map[string]any{"name": name, "description": "d", "input_schema": map[string]any{"type": "object"}})
		uses = append(uses, map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", i), "name": name, "input": map[string]any{}})
	}
	return map[string]any{
		"model": modelGLM, "max_tokens": 1000,
		"tool_choice": map[string]any{"type": "tool", "name": names[0]},
		"tools":       tools,
		"messages": []any{
			map[string]any{"role": "user", "content": "go"},
			map[string]any{"role": "assistant", "content": uses},
		},
	}
}

func wireNames(t *testing.T, wire map[string]any) (tools, calls []string, choice string) {
	t.Helper()
	tools = toolNames(wire)
	for _, it := range itemsOfType(wire, "function_call") {
		calls = append(calls, fmt.Sprint(it["name"]))
	}
	return tools, calls, fmt.Sprint(asMap(t, wire["tool_choice"])["name"])
}

func TestAlias_Lengths(t *testing.T) {
	for _, n := range []int{64, 65, 100, 128} {
		t.Run(fmt.Sprintf("%d characters", n), func(t *testing.T) {
			name := strings.Repeat("a", n)
			conv, _, wire := convert(t, toolRequest(name), glmOptions)
			tools, calls, choice := wireNames(t, wire)

			if n == 64 {
				if tools[0] != name || calls[0] != name || choice != name {
					t.Errorf("a 64 character name changed: %v %v %v", tools, calls, choice)
				}
				return
			}
			alias := tools[0]
			if alias == name || len(alias) > 64 || !wireName.MatchString(alias) {
				t.Errorf("alias %q is not a short safe name", alias)
			}
			if calls[0] != alias || choice != alias {
				t.Errorf("history %q and tool_choice %q do not use the alias %q", calls[0], choice, alias)
			}
			if conv.aliases[alias] != name {
				t.Errorf("conversion does not map %q back to the original", alias)
			}
		})
	}
}

func TestAlias_DistinctSamePrefix(t *testing.T) {
	prefix := strings.Repeat("a", 55)
	first, second := prefix+strings.Repeat("1", 20), prefix+strings.Repeat("2", 20)
	conv, _, wire := convert(t, toolRequest(first, second), glmOptions)
	tools := toolNames(wire)
	if len(tools) != 2 || tools[0] == tools[1] {
		t.Fatalf("aliases are not distinct: %v", tools)
	}
	if conv.aliases[tools[0]] != first || conv.aliases[tools[1]] != second {
		t.Errorf("aliases map to the wrong names: %v", conv.aliases)
	}
}

func TestAlias_UnsafeCharacters(t *testing.T) {
	name := "mcp.server:tool name"
	conv, _, wire := convert(t, toolRequest(name), glmOptions)
	alias := toolNames(wire)[0]
	if !wireName.MatchString(alias) || conv.aliases[alias] != name {
		t.Errorf("alias %q for %q is not safe or not remembered", alias, name)
	}
}

func TestAlias_Disabled(t *testing.T) {
	opt := glmOptions
	opt.MaxToolNameLen = 0
	for _, n := range []int{65, 128} {
		name := strings.Repeat("a", n)
		conv, _, wire := convert(t, toolRequest(name), opt)
		tools, calls, choice := wireNames(t, wire)
		if tools[0] != name || calls[0] != name || choice != name || len(conv.aliases) != 0 {
			t.Errorf("a %d character name changed with aliasing off", n)
		}
	}
}

func TestAliasFor_Deterministic(t *testing.T) {
	name := strings.Repeat("x", 100)
	if aliasFor(name, 64) != aliasFor(name, 64) {
		t.Errorf("aliasFor is not deterministic")
	}
	if got := aliasFor(name, 64); len(got) != 64 {
		t.Errorf("alias length = %d, want 64", len(got))
	}
	if got := aliasFor(name, 5); len(got) != 9 {
		t.Errorf("alias for a tiny limit = %q, want only the suffix", got)
	}
}
