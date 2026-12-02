package config_test

import (
	"regexp"
	"strings"
	"testing"
)

// slackMCPDocs returns the rendered documents of the given kind that name the Slack MCP server.
func slackMCPDocs(out, kind string) []string {
	var docs []string
	for doc := range strings.SplitSeq(out, "\n---\n") {
		if strings.Contains(doc, "kind: "+kind+"\n") && strings.Contains(doc, "name: kora-slack-mcp\n") {
			docs = append(docs, doc)
		}
	}
	return docs
}

// The Slack MCP server gets a PodDisruptionBudget only when it runs more than
// one replica, and the operator is told the replica count to scale to.
func TestChartSlackMCPReplicas(t *testing.T) {
	for _, tc := range []struct {
		replicas string
		pdb      bool
	}{{"1", false}, {"3", true}} {
		out := renderChart(t, "slackMcp:\n  replicas: "+tc.replicas+"\n")
		pdbs := slackMCPDocs(out, "PodDisruptionBudget")
		if got := len(pdbs) == 1; got != tc.pdb {
			t.Errorf("replicas %s: PodDisruptionBudget rendered = %v, want %v", tc.replicas, got, tc.pdb)
		}
		if tc.pdb && len(pdbs) == 1 && !strings.Contains(pdbs[0], "minAvailable: 1\n") {
			t.Errorf("replicas %s: PodDisruptionBudget = %s, want minAvailable 1", tc.replicas, pdbs[0])
		}
		if !regexp.MustCompile(`deployment: kora-slack-mcp\n(\s+\w+: .*\n)*?\s+replicas: ` + tc.replicas + `\n`).MatchString(out) {
			t.Errorf("replicas %s: the operator config does not carry the replica count", tc.replicas)
		}
	}
}
