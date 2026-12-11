package integrations

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

func attrMap(attrs []attribute.KeyValue) map[attribute.Key]attribute.Value {
	m := map[attribute.Key]attribute.Value{}
	for _, a := range attrs {
		m[a.Key] = a.Value
	}
	return m
}

func TestSpanAttributes(t *testing.T) {
	got := attrMap(SpanAttributes([]SpanObject{
		{Key: "atlassian:acme.atlassian.net/KORA-12", Kind: ObjectIssue, Ref: "KORA-12"},
		{Key: "github:github.com/acme/api", Kind: ObjectRepository},
		{Key: "github:github.com/acme/api@feat/x", Kind: ObjectBranch},
		{Key: "github:github.com/acme/api#12", Kind: ObjectPullRequest},
	}))
	for key, want := range map[attribute.Key]string{
		"kora.issue.key":          "KORA-12",
		"vcs.provider.name":       "github",
		"vcs.repository.url.full": "https://github.com/acme/api",
		"vcs.owner.name":          "acme",
		"vcs.repository.name":     "api",
		"vcs.change.id":           "12",
		"vcs.ref.head.name":       "feat/x",
	} {
		if got[key].AsString() != want {
			t.Errorf("%s = %q, want %q", key, got[key].AsString(), want)
		}
	}
	if keys := got["kora.source.keys"].AsStringSlice(); len(keys) != 4 {
		t.Errorf("keys = %v", keys)
	}
	if p := got["kora.source.providers"].AsStringSlice(); len(p) != 2 || p[0] != "atlassian" || p[1] != "github" {
		t.Errorf("providers = %v", p)
	}

	gitlab := attrMap(SpanAttributes([]SpanObject{{Key: "gitlab:gitlab.com/group/sub/proj!7", Kind: ObjectPullRequest}}))
	if gitlab["vcs.owner.name"].AsString() != "group/sub" || gitlab["vcs.repository.name"].AsString() != "proj" || gitlab["vcs.change.id"].AsString() != "7" {
		t.Errorf("gitlab = %v", gitlab)
	}
	if _, ok := gitlab["vcs.ref.head.name"]; ok {
		t.Error("a merge request without a branch has a head ref")
	}
	slack := attrMap(SpanAttributes([]SpanObject{{Key: "slack:T1/C1/1.2", Kind: ObjectThread}}))
	if _, ok := slack["vcs.provider.name"]; ok {
		t.Errorf("a thread has vcs attributes: %v", slack)
	}
	if SpanAttributes(nil) != nil {
		t.Error("no objects has attributes")
	}
	many := make([]SpanObject, 15)
	for i := range many {
		many[i] = SpanObject{Key: "slack:T1/C1/" + string(rune('a'+i)), Kind: ObjectThread}
	}
	if keys := attrMap(SpanAttributes(many))["kora.source.keys"].AsStringSlice(); len(keys) != maxSpanSourceKeys {
		t.Errorf("keys = %d, want %d", len(keys), maxSpanSourceKeys)
	}
}
