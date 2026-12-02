package plane

import (
	"errors"
	"reflect"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestSourceConfig(t *testing.T) {
	spec := planeSpec()
	if got := (definition{}).SourceConfig(spec); !reflect.DeepEqual(got, map[string]any{"workspace_url": "https://app.plane.so/kora"}) {
		t.Errorf("cloud config = %v", got)
	}
	spec.Endpoints.API = "https://plane.example.org/"
	if got := (definition{}).SourceConfig(spec); !reflect.DeepEqual(got, map[string]any{"workspace_url": "https://plane.example.org/kora"}) {
		t.Errorf("self-hosted config = %v", got)
	}
	var _ integrations.SourceConfigurer = definition{}
}

func TestForSource(t *testing.T) {
	a := &planeAdapter{}
	for _, config := range []map[string]any{nil, {}, {"workspace_url": 7}, {"workspace_url": "/kora"}, {"workspace_url": "ftp://plane.example.org/kora"}, {"workspace_url": "https://u:p@plane.example.org/kora"}} {
		if _, err := a.ForSource(config); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("ForSource(%v) = %v, want ErrInvalidConfig", config, err)
		}
	}
	got, err := a.ForSource(map[string]any{"workspace_url": "https://plane.example.org/kora/"})
	if err != nil || got.(*planeAdapter).workspaceURL != "https://plane.example.org/kora" {
		t.Errorf("ForSource = %+v, %v", got, err)
	}
}

// Links come from a real v2 shape: project_id, id and sequence_id, and no project identifier.
func TestSourceLinks(t *testing.T) {
	a := &planeAdapter{workspaceURL: "https://plane.example.org/kora"}
	workItem := `{"event":"workitem.updated","data":{"id":"0546c128-e749-4a62-87d6-ea01d1d1c7d2","project_id":"77682e5c-f82b-4331-9c7e-bd806e14f27f","sequence_id":250,"name":"SDK"}}`
	link := agentsclient.RunSource{
		Kind:     "trigger",
		URL:      "https://plane.example.org/kora/projects/77682e5c-f82b-4331-9c7e-bd806e14f27f/issues/0546c128-e749-4a62-87d6-ea01d1d1c7d2/",
		Label:    "Plane work item 250",
		Provider: "plane",
	}
	tests := []struct {
		name      string
		adapter   *planeAdapter
		eventType string
		body      string
		want      []agentsclient.RunSource
	}{
		{"an updated work item", a, "workitem.updated", workItem, []agentsclient.RunSource{link}},
		{"a comment links its work item", a, "workitem.comment.created", workItem, []agentsclient.RunSource{link}},
		{"a deleted work item has no data", a, "workitem.deleted", `{"data":{}}`, nil},
		{"a cycle event", a, "cycle.updated", workItem, nil},
		{"the registered adapter has no workspace", &planeAdapter{}, "workitem.updated", workItem, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.adapter.SourceLinks(tt.eventType, decodeBody(tt.body)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("SourceLinks = %+v, want %+v", got, tt.want)
			}
		})
	}
	noSeq := a.SourceLinks("workitem.created", decodeBody(`{"data":{"id":"i","project_id":"p"}}`))
	if len(noSeq) != 1 || noSeq[0].Label != "Plane work item" {
		t.Errorf("SourceLinks with no sequence id = %+v", noSeq)
	}
}
