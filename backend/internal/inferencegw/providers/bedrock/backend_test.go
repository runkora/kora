package bedrock

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	bedrockSDK "github.com/aws/aws-sdk-go-v2/service/bedrock"
	"github.com/openai/openai-go/v3"

	"github.com/openai/openai-go/v3/option"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// TestInferBackendID_MantleOpenAIV1Models verifies that every openai.gpt-* model ID except gpt-oss, and every xAI Grok model ID,
// is routed to backendMantleOpenAIV1 by both the cold-start heuristic (inferBackendID) and
// the warm-registry path (dispatchBackend).
func TestInferBackendID_MantleOpenAIV1Models(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id string
	}{
		{"openai.gpt-5.4"},
		{"openai.gpt-5.4-2026-03-05"},
		{"openai.gpt-5.5"},
		{"openai.gpt-5.5-2026-04-23"},
		{"openai.gpt-5.6-luna"},
		{"openai.gpt-5.6-sol"},
		{"openai.gpt-5.6-terra"},
		{"us.openai.gpt-5.6-terra"}, // prefixed form — stripRegionPrefix must normalise
		{"xai.grok-4.3"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			got := inferBackendID(tc.id)
			if got != backendMantleOpenAIV1 {
				t.Errorf("inferBackendID(%q) = %v, want backendMantleOpenAIV1 (%v)", tc.id, got, backendMantleOpenAIV1)
			}
		})
	}
}

// TestInferBackendID_MantleOSSModels verifies that openai.gpt-oss-* models are
// still routed to backendMantle (not backendMantleOpenAIV1) so the existing
// chat/completions path is not regressed.
func TestInferBackendID_MantleOSSModels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id string
	}{
		{"openai.gpt-oss-120b"},
		{"openai.gpt-oss-20b"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			got := inferBackendID(tc.id)
			if got != backendMantle {
				t.Errorf("inferBackendID(%q) = %v, want backendMantle (%v)", tc.id, got, backendMantle)
			}
		})
	}
}

// TestDispatchBackend_MantleOpenAIV1_WarmRegistry verifies that dispatchBackend reads
// backendMantleOpenAIV1 from a pre-populated registry (warm path).
func TestDispatchBackend_MantleOpenAIV1_WarmRegistry(t *testing.T) {
	t.Parallel()
	reg := map[string]backendID{
		"openai.gpt-5.6-terra": backendMantleOpenAIV1,
		"openai.gpt-oss-120b":  backendMantle,
	}
	c := &Connector{}
	c.modelRegistry.Store(&reg)

	cases := []struct {
		id   string
		want backendID
	}{
		{"openai.gpt-5.6-terra", backendMantleOpenAIV1},
		{"openai.gpt-oss-120b", backendMantle},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			got := c.dispatchBackend(tc.id)
			if got != tc.want {
				t.Errorf("dispatchBackend(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

// TestDispatchBackend_MantleOpenAIV1_ColdStart verifies that dispatchBackend falls back
// to inferBackendID (returning backendMantleOpenAIV1) when the registry is nil.
func TestDispatchBackend_MantleOpenAIV1_ColdStart(t *testing.T) {
	t.Parallel()
	c := &Connector{} // modelRegistry is nil — cold start

	cases := []struct {
		id   string
		want backendID
	}{
		{"openai.gpt-5.6-terra", backendMantleOpenAIV1},
		{"openai.gpt-5.4", backendMantleOpenAIV1},
		{"openai.gpt-oss-120b", backendMantle}, // must not regress
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			got := c.dispatchBackend(tc.id)
			if got != tc.want {
				t.Errorf("dispatchBackend(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

// TestDispatchBackend_MantleOpenAIV1_RegistryMiss_FallsBackToInfer verifies the case
// where the registry exists but does not contain the model (e.g. a new model
// added after the last ListModels sweep).  The fallback to inferBackendID
// must still route openai.gpt-* (except gpt-oss) and xAI Grok correctly.
func TestDispatchBackend_MantleOpenAIV1_RegistryMiss_FallsBackToInfer(t *testing.T) {
	t.Parallel()
	// Registry is non-nil but empty — every lookup misses and falls through.
	reg := map[string]backendID{}
	c := &Connector{}
	c.modelRegistry.Store(&reg)

	got := c.dispatchBackend("openai.gpt-5.6-luna")
	if got != backendMantleOpenAIV1 {
		t.Errorf("dispatchBackend(\"openai.gpt-5.6-luna\") with empty registry = %v, want backendMantleOpenAIV1", got)
	}
}

func TestMantleModelID(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"us.openai.gpt-6-sol":       "openai.gpt-6-sol",
		"global.openai.gpt-5.6-sol": "openai.gpt-5.6-sol",
		"openai.gpt-6.1-terra":      "openai.gpt-6.1-terra",
		"openai.gpt-oss-20b-1:0":    "openai.gpt-oss-20b",
		"openai.gpt-oss-120b":       "openai.gpt-oss-120b",
		"xai.grok-4.3":              "xai.grok-4.3",
	}
	for in, want := range cases {
		if got := mantleModelID(in); got != want {
			t.Errorf("mantleModelID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInferBackendID_MantleRules(t *testing.T) {
	t.Parallel()
	cases := map[string]backendID{
		"us.openai.gpt-6-sol":       backendMantleOpenAIV1,
		"global.openai.gpt-5.6-sol": backendMantleOpenAIV1,
		"openai.gpt-6.1-terra":      backendMantleOpenAIV1,
		"openai.gpt-oss-20b-1:0":    backendMantle,
	}
	for in, want := range cases {
		if got := inferBackendID(in); got != want {
			t.Errorf("inferBackendID(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestGlobalProfileBridgesChatViaRuntimeResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/openai/v1/responses" || !strings.Contains(string(body), `"model":"global.openai.gpt-6-sol"`) || !strings.Contains(string(body), `"input":[`) {
			t.Errorf("unexpected %s %s", r.URL.Path, body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`)
	}))
	defer srv.Close()
	client := openai.NewClient(option.WithBaseURL(srv.URL+"/openai/v1"), option.WithAPIKey("test"))
	c := &Connector{openaiClient: &client, logger: logging.NewLoggerWithOutput(io.Discard)}
	r, err := c.ChatCompletion(context.Background(), openai.ChatCompletionNewParams{Model: "global.openai.gpt-6-sol", Messages: []openai.ChatCompletionMessageParamUnion{openai.UserMessage("hi")}})
	if err != nil || r.Completion.Choices[0].Message.Content != "hi" {
		t.Fatalf("response %v, err %v", r, err)
	}
}

func TestMetadataKeysRespectTransport(t *testing.T) {
	for _, tc := range []struct {
		id      string
		backend backendID
		want    string
	}{
		{"eu.anthropic.claude-haiku-5-5", backendAnthropic, "eu.anthropic.claude-haiku-5-5"},
		{"global.openai.gpt-5.4", backendMantleOpenAIV1, "global.openai.gpt-5.4"},
		{"openai.gpt-oss-20b-1:0", backendMantle, "bedrock_mantle/openai.gpt-oss-20b"},
	} {
		keys := metadataKeys(tc.id, "eu-west-1", tc.backend)
		regionKey := "bedrock/eu-west-1/" + tc.want
		if strings.HasPrefix(tc.want, "bedrock_mantle/") {
			regionKey = strings.Replace(tc.want, "/", "/eu-west-1/", 1)
		}
		if len(keys) != 2 || keys[0] != regionKey || keys[1] != tc.want {
			t.Errorf("%s: %v", tc.id, keys)
		}
	}
}

func TestListModelsPreservesDeploymentEvidence(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/foundation-models":
			_, _ = io.WriteString(w, `{"modelSummaries":[{"modelId":"amazon.nova-micro-v1:0","inferenceTypesSupported":["ON_DEMAND"]}]}`)
		case "/inference-profiles":
			_, _ = io.WriteString(w, `{"inferenceProfileSummaries":[]}`)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"openai.gpt-oss-20b","context_length":8192}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	const region = "us-east-1"
	mantle := openai.NewClient(option.WithBaseURL(srv.URL+"/v1"), option.WithAPIKey("test"))
	c := &Connector{
		region: region, mantleClient: &mantle, logger: logging.NewLoggerWithOutput(io.Discard),
		bedrockClient: bedrockSDK.New(bedrockSDK.Options{
			Region: region, BaseEndpoint: aws.String(srv.URL), Credentials: credentials.NewStaticCredentialsProvider("test", "test", ""), AuthSchemePreference: []string{"sigv4"},
		}),
	}
	models, err := c.ListModels(t.Context())
	if err != nil || len(models) != 2 {
		t.Fatalf("models = %v, err = %v", models, err)
	}
	for _, m := range models {
		switch m.ModelID {
		case "amazon.nova-micro-v1:0":
			if m.DocumentedLimits.Context != 128000 || m.PublishedLimits.Context != 0 || len(m.MetadataKeys) != 2 || m.MetadataKeys[0] != "bedrock/us-east-1/amazon.nova-micro-v1:0" {
				t.Errorf("unexpected Runtime evidence %+v", m)
			}
		case "openai.gpt-oss-20b":
			if m.PublishedLimits.Context != 8192 || m.DocumentedLimits.Context != 0 || len(m.MetadataKeys) != 2 || m.MetadataKeys[0] != "bedrock_mantle/us-east-1/openai.gpt-oss-20b" {
				t.Errorf("unexpected Mantle evidence %+v", m)
			}
		default:
			t.Errorf("unexpected model %s", m.ModelID)
		}
	}
}
