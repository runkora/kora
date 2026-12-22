package config_test

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// renderDocs renders templates of the kora chart with the CI values, one
// decoded document per resource.
func renderDocs(t *testing.T, templates ...string) []map[string]any {
	t.Helper()
	return renderDocsWithValues(t, "", templates...)
}

func renderDocsWithValues(t *testing.T, values string, templates ...string) []map[string]any {
	t.Helper()
	var args []string
	for _, tpl := range templates {
		args = append(args, "-s", tpl)
	}
	var docs []map[string]any
	for doc := range strings.SplitSeq(renderChart(t, values, args...), "\n---\n") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatalf("parse rendered document: %v\n%s", err, doc)
		}
		if m != nil {
			docs = append(docs, m)
		}
	}
	return docs
}

func field(m any, path ...string) any {
	for _, p := range path {
		mm, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = mm[p]
	}
	return m
}

func TestOperatorAccess(t *testing.T) {
	docs := renderDocs(t, "templates/operator/clusterrole.yaml")
	kinds := []string{"virtualmodels", "environments", "agents", "triggersources", "triggers", "policyroles", "graders", "skillbundles"}
	granted := map[string][]any{}
	for _, d := range docs {
		rules, _ := field(d, "rules").([]any)
		for _, r := range rules {
			resources, _ := field(r, "resources").([]any)
			verbs, _ := field(r, "verbs").([]any)
			for _, res := range resources {
				granted[res.(string)] = verbs
			}
		}
	}
	for _, k := range kinds {
		if v := granted[k]; len(v) != 3 {
			t.Errorf("%s verbs = %v, want get/list/watch", k, v)
		}
		if v := granted[k+"/status"]; len(v) != 2 || v[1] != "patch" {
			t.Errorf("%s/status verbs = %v, want get/patch", k, v)
		}
	}
}

// TestOperatorReachesSkillsService checks the operator calls skills-service's
// declared routes at the service root, where skills-service serves /internal.
func TestOperatorReachesSkillsService(t *testing.T) {
	docs := renderDocs(t, "templates/operator/config.yaml")
	data, _ := field(docs[0], "data", "cmd.operator.yaml").(string)
	var module struct {
		Declared struct {
			SkillsServiceURL string `json:"skillsServiceURL"`
		} `json:"declared"`
	}
	if err := yaml.Unmarshal([]byte(data), &module); err != nil {
		t.Fatal(err)
	}
	if got := module.Declared.SkillsServiceURL; !strings.HasPrefix(got, "http://kora-skills-service.") || !strings.HasSuffix(got, ".svc.cluster.local:8098") {
		t.Errorf("skillsServiceURL = %q, want the skills-service root on port 8098", got)
	}
}
