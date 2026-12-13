package main

import (
	"encoding/json"
	"os"
	"testing"
)

// The image installs this file as Claude Code's managed settings. Its hook keys
// keep skill-declared hooks, command or http, from running on the agent pod.
func TestClaudeManagedSettings_Hooks(t *testing.T) {
	data, err := os.ReadFile("agent-clis/claude-managed-settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		AllowManagedHooksOnly *bool     `json:"allowManagedHooksOnly"`
		DisableAllHooks       *bool     `json:"disableAllHooks"`
		AllowedHTTPHookURLs   *[]string `json:"allowedHttpHookUrls"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.AllowManagedHooksOnly == nil || !*got.AllowManagedHooksOnly {
		t.Error("allowManagedHooksOnly is not true")
	}
	if got.DisableAllHooks == nil || !*got.DisableAllHooks {
		t.Error("disableAllHooks is not true")
	}
	if got.AllowedHTTPHookURLs == nil || len(*got.AllowedHTTPHookURLs) != 0 {
		t.Errorf("allowedHttpHookUrls = %v, want []", got.AllowedHTTPHookURLs)
	}
}
