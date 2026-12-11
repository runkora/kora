package plane

import (
	"context"
	"errors"
	"reflect"
	"testing"

	planeclient "github.com/runkora/kora/backend/internal/platform/clients/plane"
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
func TestObjects(t *testing.T) {
	a := &planeAdapter{workspaceURL: "https://plane.example.org/kora"}
	workItem := `{"event":"workitem.updated","data":{"id":"0546c128-e749-4a62-87d6-ea01d1d1c7d2","project_id":"77682e5c-f82b-4331-9c7e-bd806e14f27f","sequence_id":250,"name":"SDK"}}`
	obj := integrations.Object{Provider: "plane", Instance: "plane.example.org", Kind: integrations.ObjectIssue, Path: "kora/0546c128-e749-4a62-87d6-ea01d1d1c7d2", Linkable: true}
	link := integrations.LinkedSource{
		Kind:     "trigger",
		URL:      "https://plane.example.org/kora/projects/77682e5c-f82b-4331-9c7e-bd806e14f27f/issues/0546c128-e749-4a62-87d6-ea01d1d1c7d2/",
		Label:    "Plane work item 250",
		Provider: "plane",
		Object:   &obj,
	}
	tests := []struct {
		name      string
		adapter   *planeAdapter
		eventType string
		body      string
		want      []integrations.LinkedSource
	}{
		{"an updated work item", a, "workitem.updated", workItem, []integrations.LinkedSource{link}},
		{"a comment links its work item", a, "workitem.comment.created", workItem, []integrations.LinkedSource{link}},
		{"a deleted work item has no data", a, "workitem.deleted", `{"data":{}}`, nil},
		{"a cycle event", a, "cycle.updated", workItem, nil},
		{"the registered adapter has no workspace", &planeAdapter{}, "workitem.updated", workItem, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.adapter.Objects(tt.eventType, decodeBody(tt.body)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Objects = %+v, want %+v", got, tt.want)
			}
		})
	}
	noSeq := a.Objects("workitem.created", decodeBody(`{"data":{"id":"i","project_id":"p"}}`))
	if len(noSeq) != 1 || noSeq[0].Label != "Plane work item" {
		t.Errorf("Objects with no sequence id = %+v", noSeq)
	}

	// With the project's identifier the label is the work item's key.
	doc := decodeBody(workItem)
	if got := a.LinkKeyObject("workitem.updated", doc); got != "77682e5c-f82b-4331-9c7e-bd806e14f27f" {
		t.Errorf("LinkKeyObject = %q, want the project id", got)
	}
	keyed := a.KeyedObjects("workitem.updated", doc, "CON")
	if len(keyed) != 1 || keyed[0].Label != "CON-250" || keyed[0].URL != link.URL || keyed[0].Object.Ref != "CON-250" || keyed[0].Object.Key() != obj.Key() {
		t.Errorf("KeyedObjects = %+v, want CON-250 at the same URL and key", keyed)
	}
	for _, tt := range []struct{ eventType, body string }{
		{"cycle.updated", workItem},
		{"workitem.created", `{"data":{"id":"i","project_id":"p"}}`},
	} {
		if got := a.LinkKeyObject(tt.eventType, decodeBody(tt.body)); got != "" {
			t.Errorf("LinkKeyObject(%s) = %q, want none", tt.eventType, got)
		}
	}
}

func TestAccountReader_ObjectKey(t *testing.T) {
	reader, url, seen := stub(t, map[string]string{"/api/v1/workspaces/kora/projects/p-1/": `{"id":"p-1","identifier":"FAC","name":"Factory"}`})
	key, err := reader.ObjectKey(context.Background(), url, "plane_api_token", "kora", "p-1")
	if err != nil || key != "FAC" || (*seen)[0].Header.Get("X-API-Key") != "plane_api_token" {
		t.Errorf("ObjectKey = %q, %v", key, err)
	}
	if _, err := reader.ObjectKey(context.Background(), url, "plane_api_token", "kora", "p-2"); !errors.Is(err, planeclient.ErrNotFound) {
		t.Errorf("ObjectKey of an unknown project = %v, want ErrNotFound", err)
	}
}

var _ integrations.ObjectKeyReader = (*AccountReader)(nil)

func TestWorkItem_Refused(t *testing.T) {
	for _, tt := range []struct{ workspaceURL, id string }{
		{"http://[::1", "i"}, {"https://plane.example.org", "i"}, {"https://plane.example.org/kora", ""},
	} {
		if obj, ok := WorkItem(tt.workspaceURL, tt.id, ""); ok {
			t.Errorf("WorkItem(%q, %q) = %+v, want refused", tt.workspaceURL, tt.id, obj)
		}
	}
}

func TestReferences(t *testing.T) {
	got := definition{}.References("fac/FAC-161-retry for FAC-161, ABCDEFGHIJKLM-1 and fac-2")
	if !reflect.DeepEqual(got, []string{"FAC-161"}) {
		t.Errorf("References = %v, want FAC-161 once", got)
	}
}
