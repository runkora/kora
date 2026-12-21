package mcp

import (
	"errors"
	"reflect"
	"testing"
)

func TestNormalizeToolScope(t *testing.T) {
	cases := map[string]string{
		"mcp:atlassian:getJiraIssue:use": "mcp:atlassian:getjiraissue:use",
		"mcp:atlassian:getjiraissue:use": "mcp:atlassian:getjiraissue:use",
		"mcp:kora:agents.create:use":     "mcp:kora:agents:create:use",
		"mcp:kora:agents:create:use":     "mcp:kora:agents:create:use",
		"mcp:kora:Agents.Create:use":     "mcp:kora:agents:create:use",
		"mcp:kora:use":                   "mcp:kora:use",
		"mcp:srv:get issue:use":          "mcp:srv:get-issue:use",
	}
	for in, want := range cases {
		got, err := NormalizeToolScope(in)
		if err != nil || got != want {
			t.Errorf("NormalizeToolScope(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestNormalizeToolScopeMalformed(t *testing.T) {
	for _, in := range []string{"", "mcp:invoke", "mcp:use", "mcp::use", "kora:agents:use", "mcp:kora:agents", "mcp:kora:agents:read"} {
		if _, err := NormalizeToolScope(in); !errors.Is(err, ErrMalformedToolScope) {
			t.Errorf("NormalizeToolScope(%q) err = %v, want ErrMalformedToolScope", in, err)
		}
	}
}

func TestToolScopePath(t *testing.T) {
	got := ToolScopePath("Kora", "Agents.createX")
	if want := []string{"kora", "agents", "createx"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ToolScopePath = %v, want %v", got, want)
	}
}
