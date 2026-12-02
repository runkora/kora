package triggers

import (
	"errors"
	"slices"
	"testing"
)

func TestRegistry(t *testing.T) {
	r := mustRegistry()
	if _, ok := r.Get(ProviderGitHub); !ok {
		t.Fatal("github adapter must be registered")
	}
	if _, ok := r.Get(ProviderAlertmanager); !ok {
		t.Fatal("alertmanager adapter must be registered")
	}
	if _, ok := r.Get("bitbucket"); ok {
		t.Fatal("an unknown provider must not be registered")
	}
	if err := r.validateProvider(ProviderGitHub); err != nil {
		t.Errorf("validateProvider(github) = %v", err)
	}
	if err := r.validateProvider(ProviderAlertmanager); err != nil {
		t.Errorf("validateProvider(alertmanager) = %v", err)
	}
	if err := r.validateProvider("nope"); !errors.Is(err, ErrUnknownProvider) {
		t.Errorf("validateProvider(nope) = %v, want ErrUnknownProvider", err)
	}
}

// Alertmanager's declared event types are exactly the values EventType produces.
func TestAlertmanagerAdapter_DeclaredTypesMatchEventType(t *testing.T) {
	c := mustRegistry().Catalog(ProviderAlertmanager)
	if c == nil {
		t.Fatal("alertmanager has no catalog")
	}
	a := &alertmanagerAdapter{}
	var produced []string
	for _, status := range []string{"firing", "resolved"} {
		produced = append(produced, a.EventType(nil, []byte(`{"groupKey":"g","status":"`+status+`"}`)))
	}
	if !slices.Equal(c.EventTypes(), produced) {
		t.Errorf("declared %v, EventType produces %v", c.EventTypes(), produced)
	}
}

func TestMatchesCondition(t *testing.T) {
	fields := map[string]string{"action": "opened", "pr.base_ref": "main"}

	tests := []struct {
		name      string
		condition map[string][]string
		want      bool
	}{
		{"empty condition matches all", map[string][]string{}, true},
		{"single clause match", map[string][]string{"action": {"opened"}}, true},
		{"single clause no match", map[string][]string{"action": {"closed"}}, false},
		{"membership match", map[string][]string{"action": {"closed", "opened"}}, true},
		{"multi clause all match", map[string][]string{"action": {"opened"}, "pr.base_ref": {"main"}}, true},
		{"multi clause one fails", map[string][]string{"action": {"opened"}, "pr.base_ref": {"release"}}, false},
		{"empty allowed list matches nothing", map[string][]string{"action": {}}, false},
		{"nil map matches all", nil, true},
		{"missing field no match", map[string][]string{"missing": {"x"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchesCondition(tt.condition, fields); got != tt.want {
				t.Errorf("matchesCondition = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMatchesContains(t *testing.T) {
	fields := map[string]string{"comment.body": "Hey @Kora-Agent, please review", "action": "created"}

	tests := []struct {
		name     string
		contains map[string][]string
		want     bool
	}{
		{"no entries match all", nil, true},
		{"substring ignoring case", map[string][]string{"comment.body": {"@kora-agent"}}, true},
		{"absent substring", map[string][]string{"comment.body": {"@other-bot"}}, false},
		{"any listed substring", map[string][]string{"comment.body": {"@other-bot", "PLEASE"}}, true},
		{"every entry must pass", map[string][]string{"comment.body": {"review"}, "action": {"edit"}}, false},
		{"empty list matches nothing", map[string][]string{"comment.body": {}}, false},
		{"empty map matches all", map[string][]string{}, true},
		{"missing field contains nothing", map[string][]string{"comment.missing": {"x"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchesContains(tt.contains, fields); got != tt.want {
				t.Errorf("matchesContains = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGitHubAdapter_Schema(t *testing.T) {
	a, _ := mustRegistry().Get(ProviderGitHub)
	c, err := BuildCatalog(a.Schema())
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	types := c.EventTypes()
	for _, want := range []string{"issue_comment", "issues", "pull_request", "pull_request_review", "push", "workflow_run"} {
		if !slices.Contains(types, want) {
			t.Errorf("event types are missing %s", want)
		}
	}
	fields := map[string]Field{}
	for _, f := range c.Fields("issue_comment") {
		fields[f.Path] = f
	}
	if f := fields["comment.body"]; f.Group != "comment" {
		t.Errorf("comment.body = %+v, want it in the comment group", f)
	}
	action := fields["action"]
	if action.Group != eventGroup {
		t.Errorf("action group = %q, want %q", action.Group, eventGroup)
	}
	for _, want := range []string{"created", "edited", "deleted"} {
		if !slices.Contains(action.Enum, want) {
			t.Errorf("action enum %v is missing %q", action.Enum, want)
		}
	}
	if _, ok := fields["comment.reactions.+1"]; ok {
		t.Error("a key outside the field grammar must be skipped")
	}
	if _, ok := fields[metaEventType]; !ok {
		t.Error("meta fields must be appended")
	}
}
