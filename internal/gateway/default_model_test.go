package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gesta-run/subpool/internal/adapter"
	"github.com/gesta-run/subpool/internal/domain"
)

func TestResolveDefaultModelRewritesModelAndEffort(t *testing.T) {
	route := domain.KeyRoute{
		DefaultModel: domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"},
		Pool:         domain.Pool{ChatCredits: &domain.ChatCreditRoute{Enabled: true, Models: map[string]string{"gpt-example": "gpt-substitute"}}},
	}
	for _, test := range []struct{ kind, body, want string }{
		{"chat_completions", `{"model":"default","messages":[],"reasoning_effort":"low"}`, `{"messages":[],"model":"gpt-example","reasoning_effort":"high"}`},
		{"responses", `{"model":"default","input":"hi"}`, `{"input":"hi","model":"gpt-example","reasoning":{"effort":"high"}}`},
		{"responses", `{"model":"default","reasoning":{"summary":"auto","effort":"low"}}`, `{"model":"gpt-example","reasoning":{"effort":"high","summary":"auto"}}`},
		{"responses", `{"model":"default","reasoning":null}`, `{"model":"gpt-example","reasoning":{"effort":"high"}}`},
	} {
		resolved, request, ok := resolveDefaultModel(httptest.NewRecorder(), route, adapter.Request{Kind: test.kind, Model: "default", Body: []byte(test.body)})
		if !ok || request.Model != "gpt-example" || string(request.Body) != test.want {
			t.Fatalf("ok=%v model=%q body=%s want=%s", ok, request.Model, request.Body, test.want)
		}
		if got := resolved.Pool.ChatCredits.Models["gpt-example"]; got != "gpt-example" {
			t.Fatalf("credits substituted the default model with %q", got)
		}
	}
	if route.Pool.ChatCredits.Models["gpt-example"] != "gpt-substitute" {
		t.Fatal("resolving a request changed the pool's credit policy")
	}
}

func TestExplicitModelIsNotRewritten(t *testing.T) {
	body := `{"model":"gpt-named","reasoning_effort":"low"}`
	route := domain.KeyRoute{DefaultModel: domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"}}
	_, request, ok := resolveDefaultModel(httptest.NewRecorder(), route, adapter.Request{Kind: "chat_completions", Model: "gpt-named", Body: []byte(body)})
	if !ok || request.Model != "gpt-named" || string(request.Body) != body {
		t.Fatalf("ok=%v request=%+v", ok, request)
	}
}

func TestDefaultModelMustBeConfigured(t *testing.T) {
	server, _, _, key := newTestServer(t)
	response := serveGateway(t, server, key, "/v1/chat/completions", `{"model":"default","messages":[]}`)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "subpool_default_model_unset") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestDefaultModelKeepsEffortOnCredits(t *testing.T) {
	route := domain.KeyRoute{DefaultModel: domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"}}
	_, request, _ := resolveDefaultModel(httptest.NewRecorder(), route, adapter.Request{Kind: "chat_completions", Model: "default", Body: []byte(`{"model":"default","max_tokens":10}`)})
	translated, err := translatePromotionalRequest(request, request.Model)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(translated.Body, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["model"] != "gpt-example" || fields["reasoning_effort"] != "high" || fields["max_completion_tokens"] != float64(10) {
		t.Fatalf("credits request=%v", fields)
	}
}
