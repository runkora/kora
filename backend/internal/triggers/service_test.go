package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

const testTenant = "t-1"

func prBody(action, baseRef string) []byte {
	return fmt.Appendf(nil, `{"action":%q,
		"pull_request":{"number":42,"title":"Add widget","html_url":"https://x/pull/42",
			"head":{"ref":"feature"},"base":{"ref":%q},"user":{"login":"alice"}},
		"repository":{"full_name":"acme/widgets"},"sender":{"login":"bob"}}`, action, baseRef)
}

// githubSig signs body the way GitHub does.
func githubSig(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// applySource applies a source the way an Integration's TriggerSource is
// applied, with the config the Integration projects, or none for "".
func applySource(t *testing.T, sources *SourceService, provider, name, config, secret string) (string, declarative.Result) {
	t.Helper()
	ts := v1alpha1.TriggerSourceSpec{Provider: provider, Enabled: true, SigningSecretRef: v1alpha1.SecretKeyRef{Name: name, Key: "secret"}}
	if config != "" {
		ts.Config = &runtime.RawExtension{Raw: []byte(config)}
	}
	spec, err := json.Marshal(ts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := sources.Apply(context.Background(), declarative.Item{
		TenantID: testTenant, Name: name, UID: "uid-" + name, Generation: 1, Spec: spec, Secret: []byte(secret), Integration: name,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return res.ID, res
}

// integrationSource projects a source the way an Integration's TriggerSource is
// applied. GitHub, Slack, Plane, GitLab and Atlassian sources exist only this way.
func integrationSource(t *testing.T, sources *SourceService, name, provider, secret string) *SourceResponse {
	t.Helper()
	id, res := applySource(t, sources, provider, name, "", secret)
	if res.Outcome != declarative.OutcomeProjected {
		t.Fatalf("Apply %s source: outcome %q (%s)", provider, res.Outcome, res.Message)
	}
	src, err := sources.GetSource(context.Background(), testTenant, id)
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	return &SourceResponse{WebhookSource: *src, WebhookPath: sources.WebhookPath(src.ID), Secret: secret}
}

// apiSource creates a source through the API. Alertmanager stands for the
// providers that stay plain sources.
func apiSource(t *testing.T, sources *SourceService) *SourceResponse {
	t.Helper()
	resp, err := sources.CreateSource(context.Background(), testTenant, CreateSourceRequest{Name: "am", Provider: ProviderAlertmanager})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	return resp
}

func mustSource(t *testing.T, sources *SourceService) *SourceResponse {
	t.Helper()
	return integrationSource(t, sources, "gh", ProviderGitHub, "gh-signing-secret")
}

func mustTrigger(t *testing.T, triggers *TriggerService, sourceID string, cond map[string][]string, prompt string) *Trigger {
	t.Helper()
	tr, err := triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
		SourceID:       sourceID,
		Name:           "rev",
		AgentTypeID:    "at-1",
		AgentSlug:      "code-reviewer",
		EventType:      "pull_request",
		MatchCondition: cond,
		PromptTemplate: prompt,
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	return tr
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

// ── Shared helpers ─────────────────────────────────────────────────────────────────

//go:fix inline
func admissionPtr[T any](v T) *T { return new(v) }

func sign(secret string, body []byte) http.Header {
	return http.Header{
		"X-Hub-Signature-256": {githubSig(secret, body)},
		"X-Github-Event":      {"pull_request"},
		"X-Github-Delivery":   {"delivery-1"},
	}
}

func dispatchSetup(t *testing.T, cond map[string][]string, prompt string) (*Service, *testDeps, WebhookSource, string) {
	t.Helper()
	svc, deps := newTestService(t)
	src := mustSource(t, deps.sources)
	mustTrigger(t, deps.triggers, src.ID, cond, prompt)
	stored, _ := deps.repo.GetSourceByID(context.Background(), src.ID)
	delID := "deliv-x"
	_, _ = deps.repo.InsertDelivery(context.Background(), &Delivery{
		ID: delID, TenantID: testTenant, SourceID: src.ID, EventType: "pull_request", Status: StatusVerified,
	})
	// CreateTrigger mints a source token to resolve the agent type; clear that so
	// dispatch tests observe only the dispatch-time mint.
	deps.minter.reset()
	return svc, deps, *stored, delID
}

// newAdmissionTrigger stores a trigger with the given admission settings and
// returns it, so admission tests do not depend on the creation path.
func newAdmissionTrigger(t *testing.T, deps *testDeps, overflow string, maxParallel, depth int16) Trigger {
	t.Helper()
	trig := &Trigger{
		ID: "adm-" + overflow, Name: "adm-" + overflow, TenantID: testTenant, Kind: KindManual,
		PrincipalID: "trigger:adm", AgentTypeID: "at-1", Enabled: true,
		Overflow: overflow, MaxParallel: maxParallel, MaxQueueDepth: depth,
		AutopauseEnabled: true,
	}
	if err := deps.repo.CreateTrigger(context.Background(), trig, nil); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	return *trig
}

// enqueue records a delivery and admits it, returning the delivery id.
func enqueue(t *testing.T, svc *Service, deps *testDeps, trig Trigger, n int) []string {
	t.Helper()
	var ids []string
	for i := range n {
		id := fmt.Sprintf("d-%s-%d", trig.ID, i)
		tid := trig.ID
		if _, err := deps.repo.InsertDelivery(context.Background(), &Delivery{
			ID: id, TenantID: testTenant, TriggerID: &tid, Kind: trig.Kind, Status: StatusVerified,
		}); err != nil {
			t.Fatalf("insert delivery: %v", err)
		}
		svc.admit(context.Background(), trig, id, nil)
		ids = append(ids, id)
	}
	return ids
}

// mustWebhookTrigger stores a webhook trigger with dedupe on or off, which is
// the setting that decides whether a repeat arrival is suppressed or re-run.
func mustWebhookTrigger(t *testing.T, triggers *TriggerService, sourceID, name string, dedupe bool) *Trigger {
	t.Helper()
	tr, err := triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
		SourceID:       sourceID,
		Name:           name,
		AgentTypeID:    "at-1",
		EventType:      "pull_request",
		PromptTemplate: "review {{ pr.number }}",

		AdmissionSettings: AdmissionSettings{DedupeEnabled: &dedupe},
	})
	if err != nil {
		t.Fatalf("CreateTrigger(%s): %v", name, err)
	}
	return tr
}

// mustManualTrigger stores a manual trigger with one declared input.
func mustManualTrigger(t *testing.T, triggers *TriggerService) *Trigger {
	t.Helper()
	tr, err := triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
		Kind:           KindManual,
		Name:           "deploy",
		AgentTypeID:    "at-1",
		PromptTemplate: "deploy {{ var.env }}",
		ManualConfig:   &ManualConfig{Inputs: []InputField{{Name: "env", Type: InputTypeText, Required: true}}},
	})
	if err != nil {
		t.Fatalf("CreateTrigger(manual): %v", err)
	}
	return tr
}
