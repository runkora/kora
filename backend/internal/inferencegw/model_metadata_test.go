package inferencegw

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMetadataEstimatesStaySeparate(t *testing.T) {
	var r RoutingEngine
	src := NewLiteLLMPricingSource("")
	if err := r.ConfigureMetadata(nil, src); err != nil {
		t.Fatal(err)
	}
	now := r.metadata.contexts.expires.AddDate(0, 0, -30)
	id := "amazon.nova-micro-v1:0"
	pm := ProviderModel{Provider: "bedrock:dev", ModelID: id, MetadataKeys: []string{"bedrock/eu-west-1/" + id, id}}
	src.metadata.refresh(map[string]json.RawMessage{
		id:                        json.RawMessage(`{"litellm_provider":"bedrock_converse","max_input_tokens":128000,"max_output_tokens":10000}`),
		"bedrock/eu-west-1/" + id: json.RawMessage(`{"litellm_provider":"bedrock","max_input_tokens":85000,"max_output_tokens":8192,"supports_function_calling":false}`),
	}, now)
	src.metadata.refresh(nil, now)
	e := r.metadata.evidence(&pm, now)
	if e.limits() != (TokenLimits{}) || e.ContextEstimate == nil || e.ContextEstimate.Tokens != 128000 || e.Advisory == nil || e.Advisory.Input != 85000 || e.Advisory.Tools == nil || *e.Advisory.Tools {
		t.Fatalf("metadata: %+v", e)
	}
	if r.metadata.evidence(&pm, now.Add(73*time.Hour)).Advisory != nil {
		t.Fatal("stale advisory")
	}
	if r.metadata.evidence(&pm, r.metadata.contexts.expires).ContextEstimate != nil {
		t.Fatal("stale context")
	}
	pm.Provider = "azure:dev"
	if e = r.metadata.evidence(&pm, now); e.Advisory != nil || e.ContextEstimate != nil {
		t.Fatal("crossed provider boundary")
	}
}

func TestCommonLimits(t *testing.T) {
	var r RoutingEngine
	override := DeploymentLimit{Provider: "compatible:one", ModelID: "m", Limits: TokenLimits{Context: 64000, Output: 4096}}
	if err := r.ConfigureMetadata([]DeploymentLimit{override}, NewLiteLLMPricingSource("")); err != nil {
		t.Fatal(err)
	}
	p := []ProviderModel{
		{Provider: "compatible:one", ModelID: "m", PublishedLimits: TokenLimits{Context: 32000, Input: 30000, Output: 8000}},
		{Provider: "compatible:two", ModelID: "m", PublishedLimits: TokenLimits{Input: 20000, Output: 16000}},
	}
	idx := buildProviderModelIndex(p)
	vm := VirtualModel{Routes: []VirtualModelRoute{{Provider: p[0].Provider, ModelID: "m", Enabled: true}, {Provider: p[1].Provider, ModelID: "m", Enabled: true}}}
	connectors := map[ProviderName]ProviderConnector{p[0].Provider: nil, p[1].Provider: nil}
	got := r.metadata.commonLimits(vm, idx, nil, connectors)
	if got != (TokenLimits{Input: 20000, Output: 4096}) {
		t.Errorf("unknown context should stay unknown: %+v", got)
	}
	got = r.metadata.commonLimits(vm, idx, map[string]bool{"compatible:two/m": true}, connectors)
	if got != (TokenLimits{Context: 32000, Input: 30000, Output: 4096}) {
		t.Errorf("disabled route or over-ride raised ceiling: %+v", got)
	}
	b, err := json.Marshal(modelObject{TokenLimits: got})
	if err != nil || !strings.Contains(string(b), `"context_length":32000`) {
		t.Fatalf("response: %s %v", b, err)
	}
}

func TestMetadataRejectsInvalidDeploymentSettings(t *testing.T) {
	var r RoutingEngine
	o := DeploymentLimit{Provider: "azure:private", ModelID: "prod", Limits: TokenLimits{Input: 9000}}
	for _, settings := range [][]DeploymentLimit{{o, o}, {{Provider: o.Provider, ModelID: o.ModelID, Limits: TokenLimits{Input: 4, Context: 1}}}, {{Provider: o.Provider, ModelID: o.ModelID, Limits: TokenLimits{Output: -1}}}} {
		if err := r.ConfigureMetadata(settings, NewLiteLLMPricingSource("")); err == nil {
			t.Errorf("accepted %+v", settings)
		}
	}
}

func TestListedLimits(t *testing.T) {
	if l := ListedLimits(`{"context_length":64000,"max_input_tokens":20000,"max_output_tokens":4096,"top_provider":{"context_length":32000}}`); l != (TokenLimits{Context: 32000, Input: 20000, Output: 4096}) {
		t.Fatalf("explicit limits: %+v", l)
	}
	if l := ListedLimits(`{"id":"gpt","max_tokens":1000,"top_provider":{"max_completion_tokens":32000}}`); l != (TokenLimits{}) {
		t.Fatalf("guessed limit: %+v", l)
	}
}

func TestMetadataEligibilityAndClampedWindow(t *testing.T) {
	l := ListedLimits(`{"context_length":64000,"max_input_tokens":64000,"max_output_tokens":4096,"top_provider":{"context_length":32000}}`)
	if !l.valid() || l.Input != 32000 || l.Context != 32000 || l.Output != 4096 {
		t.Fatalf("clamped limits %+v", l)
	}
	var r RoutingEngine
	if err := r.ConfigureMetadata(nil, nil); err == nil || !r.metadata.contexts.expires.IsZero() {
		t.Fatal("invalid configuration published")
	}
	p := []ProviderModel{
		{Provider: "compatible:one", ModelID: "a", Dialects: []APIDialect{DialectOpenAI}},
		{Provider: "compatible:one", ModelID: "b", Dialects: []APIDialect{DialectAnthropic}},
		{Provider: "compatible:two", ModelID: "c", Dialects: []APIDialect{DialectResponses}},
	}
	var vm VirtualModel
	for _, m := range p {
		vm.Routes = append(vm.Routes, VirtualModelRoute{Provider: m.Provider, ModelID: m.ModelID, Enabled: true})
	}
	_, _, d, _ := aggregateVMMetadata(vm, buildProviderModelIndex(p), map[string]bool{"compatible:one/b": true}, map[ProviderName]ProviderConnector{"compatible:one": nil})
	if len(d) != 1 || d[0] != DialectOpenAI {
		t.Fatalf("unavailable dialect %v", d)
	}
}
