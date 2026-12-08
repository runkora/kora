package podenv

import (
	"regexp"
	"testing"
)

// Every $(VAR) in OTEL_RESOURCE_ATTRIBUTES names a downward API entry defined before it.
// Kubernetes expands only earlier entries and leaves the rest as literal text.
func TestEnvReferencesEarlierEntries(t *testing.T) {
	defined := map[string]string{}
	for _, e := range Env() {
		if e.Name != "OTEL_RESOURCE_ATTRIBUTES" {
			defined[e.Name] = e.ValueFrom.FieldRef.FieldPath
			continue
		}
		want := map[string]string{"POD_UID": "metadata.uid", "POD_NAME": "metadata.name", "POD_NAMESPACE": "metadata.namespace"}
		for _, ref := range regexp.MustCompile(`\$\((\w+)\)`).FindAllStringSubmatch(e.Value, -1) {
			if defined[ref[1]] != want[ref[1]] {
				t.Errorf("$(%s) refers to %q, want %q", ref[1], defined[ref[1]], want[ref[1]])
			}
		}
		if e.Value != "service.instance.id=$(POD_UID),k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE)" {
			t.Errorf("OTEL_RESOURCE_ATTRIBUTES = %q", e.Value)
		}
		return
	}
	t.Fatal("no OTEL_RESOURCE_ATTRIBUTES entry")
}
