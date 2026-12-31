package inferencegw_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/compatible"
	"github.com/runkora/kora/backend/internal/platform/api"
	ip "github.com/runkora/kora/backend/internal/platform/inferenceproviders/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// lookupSchema has the fields Claude Code sends that the SDK's schema type does
// not model.
const (
	lookupSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"id":{"$ref":"#/$defs/id"},"a":{"type":"string"}},"required":["id"],"additionalProperties":false,"$defs":{"id":{"type":"integer"}}}`
	plainSchema  = `{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"string"}},"required":["b"]}`
)

// upstreamReplies holds a minimal success for each API the stub serves.
var upstreamReplies = map[string]struct{ contentType, body string }{
	"/v1/messages": {"text/event-stream", "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":3,"output_tokens":0}}}` + "\n\n" +
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"pong"}}` + "\n\n" +
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n" +
		"event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}` + "\n\n" +
		"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"},
	"/v1/chat/completions": {"application/json", `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`},
	"/v1/responses":        {"application/json", `{"id":"r1","object":"response","created_at":1,"model":"m","status":"completed","output":[{"type":"message","id":"m1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"pong","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`},
}

// Providers cache a prompt by its leading bytes, and tools come first. The same
// request must therefore reach the provider as the same bytes each time, with
// every schema field the client sent.
func TestToolSchemasReachTheProviderInAFixedOrder(t *testing.T) {
	messages := `{"model":"test/m","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"lookup","input_schema":` + lookupSchema + `},{"name":"plain","input_schema":` + plainSchema + `}]}`
	chat := `{"model":"test/m","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":` + lookupSchema + `}},{"type":"function","function":{"name":"plain","parameters":` + plainSchema + `}}]}`
	responses := `{"model":"test/m","input":"hi","tools":[{"type":"function","name":"lookup","strict":false,"parameters":` + lookupSchema + `},{"type":"function","name":"plain","strict":false,"parameters":` + plainSchema + `}]}`

	for _, tc := range []struct {
		name, path, body string
		serves           ip.API
		upstream         string
	}{
		{"messages", "/v1/messages", messages, ip.APIMessages, "/v1/messages"},
		{"messages stream", "/v1/messages", strings.Replace(messages, "{", `{"stream":true,`, 1), ip.APIMessages, "/v1/messages"},
		{"chat to messages", "/v1/chat/completions", chat, ip.APIMessages, "/v1/messages"},
		{"responses to messages", "/v1/responses", responses, ip.APIMessages, "/v1/messages"},
		{"messages to chat", "/v1/messages", messages, ip.APIChatCompletions, "/v1/chat/completions"},
		{"messages to responses", "/v1/messages", messages, ip.APIResponses, "/v1/responses"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []string
			stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if r.URL.Path != tc.upstream {
					t.Errorf("upstream path = %s, want %s", r.URL.Path, tc.upstream)
				}
				bodies = append(bodies, string(b))
				w.Header().Set("Content-Type", upstreamReplies[r.URL.Path].contentType)
				_, _ = io.WriteString(w, upstreamReplies[r.URL.Path].body)
			}))
			t.Cleanup(stub.Close)
			mux := gatewayTo(t, stub.URL+"/v1", tc.serves)

			const requests = 30
			for range requests {
				claims := &token.PlatformClaims{
					RegisteredClaims: jwt.RegisteredClaims{Subject: "user-1"},
					Kora:             token.KoraClaims{TenantID: "tenant-1", PrincipalType: token.PrincipalTypeHuman},
				}
				req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req.WithContext(token.WithClaims(req.Context(), claims)))
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d: %s", rec.Code, rec.Body)
				}
			}
			if len(bodies) != requests {
				t.Fatalf("upstream saw %d requests, want %d", len(bodies), requests)
			}
			distinct := map[string]bool{}
			for _, b := range bodies {
				distinct[b] = true
			}
			if len(distinct) != 1 {
				t.Errorf("one request reached the provider as %d different bodies", len(distinct))
			}
			for i, want := range []string{lookupSchema, plainSchema} {
				if got := sentSchema(t, bodies[0], i); !reflect.DeepEqual(got, decodeSchema(t, want)) {
					t.Errorf("tool %d schema = %v, want %s", i, got, want)
				}
			}
		})
	}
}

// gatewayTo serves the real handlers, routing and compatible connector in front
// of baseURL.
func gatewayTo(t *testing.T, baseURL string, serves ip.API) http.Handler {
	t.Helper()
	logger := logging.NewLoggerWithOutput(io.Discard)
	conn, err := compatible.New(compatible.Config{BaseURL: baseURL, APIKey: "k", APIs: []ip.API{serves}}, "compatible:stub", logger)
	if err != nil {
		t.Fatal(err)
	}
	router := inferencegw.NewRoutingEngine(map[inferencegw.ProviderName]inferencegw.ProviderConnector{"compatible:stub": conn}, nil, nil)
	inferencegw.LoadTestCatalog(router, []inferencegw.VirtualModel{{
		Family: "test", Name: "m", Enabled: true, Strategy: inferencegw.VirtualStrategyPriority,
		Routes: []inferencegw.VirtualModelRoute{{Provider: "compatible:stub", ModelID: "m", Priority: 1, Enabled: true}},
	}})
	svc := inferencegw.NewService(allowAll{}, router, inferencegw.NewStaticPricingCache(nil), &usageSink{}, nil, logger)
	mux := api.NewMux(context.Background(), logger)
	mux.SetBasePath("/v1")
	inferencegw.NewController(context.Background(), svc, nil, nil, "/v1", nil, nil, logger).Boot(mux)
	return mux
}

// sentSchema returns the schema of tool i, wherever the API of body keeps it.
func sentSchema(t *testing.T, body string, i int) any {
	t.Helper()
	var sent struct {
		Tools []struct {
			InputSchema any `json:"input_schema"`
			Parameters  any `json:"parameters"`
			Function    struct {
				Parameters any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(body), &sent); err != nil || len(sent.Tools) <= i {
		t.Fatalf("no tool %d in %s: %v", i, body, err)
	}
	for _, s := range []any{sent.Tools[i].InputSchema, sent.Tools[i].Parameters, sent.Tools[i].Function.Parameters} {
		if s != nil {
			return s
		}
	}
	return nil
}

func decodeSchema(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
