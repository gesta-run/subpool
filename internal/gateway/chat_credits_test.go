package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/adapter"
	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
	"github.com/gesta-run/subpool/internal/provider/openaicompat"
	"github.com/gesta-run/subpool/internal/store"
)

type creditChatStore struct {
	*fakeStore
	accounts map[string]domain.ProviderAccount
}

func (s *creditChatStore) GetProviderAccount(_ context.Context, id string) (domain.ProviderAccount, error) {
	if account, ok := s.accounts[id]; ok {
		return account, nil
	}
	return domain.ProviderAccount{}, store.ErrNotFound
}

type creditChatProvider struct {
	t              *testing.T
	accounts       []string
	exhausted      map[string]bool
	allowResponses bool
	fallbackModel  string
	effort         string
}

func (p *creditChatProvider) Responses(_ context.Context, body []byte, _ http.Header, creds openaicompat.Credentials) (*http.Response, error) {
	if !p.allowResponses {
		p.t.Fatal("chat request unexpectedly changed protocol")
	}
	p.accounts = append(p.accounts, creds.APIKey)
	if creds.APIKey == "bailian" || !strings.Contains(string(body), `"model":"gpt-example"`) {
		p.t.Fatal("Responses did not use the promotional mapping")
	}
	if p.exhausted[creds.APIKey] {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"code":"insufficient_quota"}}`))}, nil
	}
	return sseResponse(http.StatusOK, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_example\",\"model\":\"gpt-example\",\"output\":[],\"usage\":{\"input_tokens\":2,\"output_tokens\":1}}}\n\n"), nil
}

func (p *creditChatProvider) ChatCompletions(_ context.Context, body []byte, _ http.Header, creds openaicompat.Credentials) (*http.Response, error) {
	p.accounts = append(p.accounts, creds.APIKey)
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		p.t.Fatal(err)
	}
	status := http.StatusOK
	if p.effort != "" && request["reasoning_effort"] != p.effort {
		p.t.Fatalf("reasoning effort changed: %v", request)
	}
	payload := `{"id":"example","model":"` + p.fallbackModel + `","usage":{"prompt_tokens":2,"completion_tokens":1}}`
	if creds.APIKey != "bailian" {
		if request["model"] != "gpt-example" || request["max_completion_tokens"] != float64(15) ||
			request["response_format"] == nil || request["temperature"] != nil || request["enable_thinking"] != nil || request["max_tokens"] != nil {
			p.t.Fatalf("promotional request=%v", request)
		}
		payload = `{"id":"example","model":"gpt-example","usage":{"prompt_tokens":2,"completion_tokens":1}}`
		if p.exhausted[creds.APIKey] {
			status = http.StatusTooManyRequests
			payload = `{"error":{"code":"insufficient_quota"}}`
		}
	} else if request["model"] != p.fallbackModel || request["enable_thinking"] != false || request["max_tokens"] != float64(15) {
		p.t.Fatalf("fallback request=%v", request)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

func TestChatCreditRouting(t *testing.T) {
	for _, test := range []struct {
		name          string
		promoOnly     bool
		responsesOnly bool
		unmapped      bool
		defaultModel  bool
		enabled       bool
		expired       bool
		stale         bool
		exhausted     map[string]bool
		want          []string
	}{
		{name: "prefers earliest expiry", enabled: true, want: []string{"earlier"}},
		{name: "uses next grant after rejection", enabled: true, exhausted: map[string]bool{"earlier": true}, want: []string{"earlier", "later"}},
		{name: "falls back after both rejections", enabled: true, exhausted: map[string]bool{"earlier": true, "later": true}, want: []string{"earlier", "later", "bailian"}},
		{name: "default model needs no mapping", defaultModel: true, unmapped: true, enabled: true, want: []string{"earlier"}},
		{name: "default model falls back after both rejections", defaultModel: true, unmapped: true, enabled: true, exhausted: map[string]bool{"earlier": true, "later": true}, want: []string{"earlier", "later", "bailian"}},
		{name: "skips expired credits", enabled: true, expired: true, want: []string{"bailian"}},
		{name: "keeps unexpired credits during billing outage", enabled: true, stale: true, want: []string{"earlier"}},
		{name: "switch off", want: []string{"bailian"}},
		{name: "grant only succeeds", promoOnly: true, enabled: true, want: []string{"earlier"}},
		{name: "stateless Responses uses a grant", promoOnly: true, responsesOnly: true, enabled: true, want: []string{"earlier"}},
		{name: "stateless Responses stops at exhaustion", promoOnly: true, responsesOnly: true, enabled: true, exhausted: map[string]bool{"earlier": true, "later": true}, want: []string{"earlier", "later"}},
		{name: "stateless Responses stops with no mapping", promoOnly: true, responsesOnly: true, enabled: true, unmapped: true},
		{name: "grant only stops after both rejections", promoOnly: true, enabled: true, exhausted: map[string]bool{"earlier": true, "later": true}, want: []string{"earlier", "later"}},
		{name: "grant only stops at expiry", promoOnly: true, enabled: true, expired: true},
		{name: "grant only stops on missing mapping", promoOnly: true, enabled: true, unmapped: true},
		{name: "grant only stops when switch is off", promoOnly: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, fixture, _, key := newTestServer(t)
			now := time.Now()
			makeAccount := func(id, url string, expiry time.Time) domain.ProviderAccount {
				checked := now
				if test.stale {
					checked = now.Add(-48 * time.Hour)
				}
				raw, _ := json.Marshal(openaicompat.Credentials{
					BaseURL: url, APIKey: id, OpenAIBilling: &openaibilling.Credentials{
						AdminKey: "sk-admin-example", OrganizationID: "org-example", GrantAmount: 20, GrantStartAt: now.Add(-time.Hour).Unix(), GrantExpiresAt: expiry.Unix(),
					},
				})
				enc, _ := server.cipher.Encrypt(raw)
				snapshot, _ := json.Marshal(openaibilling.Snapshot{PlanType: openaibilling.PlanType,
					Balance: openaibilling.Balance{Granted: 20, Remaining: 10, ExpiresAt: expiry.Unix(), GrantStartAt: now.Add(-time.Hour).Unix()},
				})
				return domain.ProviderAccount{ID: id, Provider: domain.ProviderOpenAICompatible, CredentialType: domain.CredentialAPIKey, CredentialCiphertext: enc,
					Status: domain.AccountActive, QuotaSnapshot: snapshot, QuotaCheckedAt: &checked}
			}
			expiry := now.Add(24 * time.Hour)
			if test.expired {
				expiry = now.Add(-time.Hour)
			}
			store := &creditChatStore{fakeStore: fixture, accounts: map[string]domain.ProviderAccount{
				"earlier": makeAccount("earlier", "https://api.openai.com/v1", expiry),
				"later":   makeAccount("later", "https://api.openai.com/v1", expiry.Add(time.Minute)),
			}}
			server.store = store
			fixture.route.Pool.ChatCredits = &domain.ChatCreditRoute{Enabled: test.enabled, AccountIDs: []string{"later", "earlier"}, Models: map[string]string{"qwen-example": "gpt-example"}}
			if test.promoOnly {
				fixture.route.Key.Scopes = []string{domain.ScopeOpenAIPromotionalChat}
			}
			if test.responsesOnly {
				fixture.route.Key.Scopes = []string{domain.ScopeOpenAIPromotionalResponses}
			}
			if test.unmapped {
				fixture.route.Pool.ChatCredits.Models = nil
			}
			fixture.route.DefaultModel = domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"}
			fixture.route.Pool.Provider = domain.ProviderOpenAICompatible
			fixture.route.Account = makeAccount("bailian", "https://example.test/v1", expiry)
			provider := &creditChatProvider{t: t, exhausted: test.exhausted, allowResponses: test.responsesOnly}
			server.compatible = provider
			path := "/v1/chat/completions"
			body := `{"model":"qwen-example","messages":[],"max_tokens":15,"enable_thinking":false,"temperature":0,"response_format":{"type":"json_object"}}`
			if test.responsesOnly {
				path = "/v1/responses"
				body = `{"model":"qwen-example","store":false,"input":[{"type":"function_call_output","call_id":"call_example","output":"{}"}],"tools":[{"type":"function","name":"lookup"}]}`
			}
			fallbackModel := "qwen-example"
			if test.defaultModel {
				body = strings.Replace(body, "qwen-example", domain.DefaultModelAlias, 1)
				fallbackModel = "gpt-example"
				provider.effort = "high"
			}
			provider.fallbackModel = fallbackModel
			response := serveGateway(t, server, key, path, body)
			status := http.StatusOK
			if test.promoOnly && (len(test.want) == 0 || len(test.exhausted) == len(test.want)) {
				status = http.StatusServiceUnavailable
			}
			if response.Code != status || !reflect.DeepEqual(provider.accounts, test.want) {
				t.Fatalf("status=%d body=%s attempts=%v want=%v", response.Code, response.Body.String(), provider.accounts, test.want)
			}
			if status == http.StatusServiceUnavailable {
				if response.Header().Get(chatRouteHeader) != "" || !strings.Contains(response.Body.String(), "subpool_promotional_credits_unavailable") {
					t.Fatalf("incorrect grant-only failure %s", response.Body.String())
				}
			} else if test.want[len(test.want)-1] == "bailian" {
				if response.Header().Get(chatRouteHeader) != "" || !strings.Contains(response.Body.String(), `"model":"`+fallbackModel+`"`) {
					t.Fatalf("incorrect fallback response %s", response.Body.String())
				}
			} else if response.Header().Get(chatRouteHeader) != "openai-promotional" || !strings.Contains(response.Body.String(), `"model":"gpt-example"`) {
				t.Fatalf("incorrect promotional response %s", response.Body.String())
			}
			if len(fixture.availabilityUpdates) != len(test.exhausted) {
				t.Fatalf("exhaustion updates=%v", fixture.availabilityUpdates)
			}
		})
	}
}

func TestPromotionalStatelessResponsesPreservesToolHistory(t *testing.T) {
	body := []byte(`{"model":"qwen-example","store":false,"temperature":0,"input":[{"type":"function_call_output","call_id":"call_example","output":"{}"}],"max_output_tokens":100,"tools":[{"type":"function","name":"example"}]}`)
	request, err := translatePromotionalRequest(adapter.Request{Kind: "responses", Model: "qwen-example", Body: body}, "gpt-example")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]json.RawMessage
	_ = json.Unmarshal(body, &want)
	delete(want, "temperature")
	want["model"] = json.RawMessage(`"gpt-example"`)
	want["reasoning"] = json.RawMessage(`{"effort":"low"}`)
	var got map[string]json.RawMessage
	_ = json.Unmarshal(request.Body, &got)
	if request.Model != "gpt-example" || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected Responses translation: %s", request.Body)
	}
}

func TestPromotionalChatKeyCannotUseOtherEndpoints(t *testing.T) {
	server, fixture, _, key := newTestServer(t)
	fixture.route.Key.Scopes = []string{domain.ScopeOpenAIPromotionalChat}
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/images/generations", "/v1/images/edits"} {
		response := serveGateway(t, server, key, path, `{"model":"example"}`)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
	}
}

func TestPromotionalResponsesRejectsOtherPathsAndHostedState(t *testing.T) {
	server, fixture, _, key := newTestServer(t)
	fixture.route.Key.Scopes = []string{domain.ScopeOpenAIPromotionalResponses}
	for _, path := range []string{"/v1/chat/completions", "/v1/responses/compact", "/v1/images/generations", "/v1/images/edits"} {
		response := serveGateway(t, server, key, path, `{"model":"example"}`)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
	}
	for _, body := range []string{
		`{"model":"example","input":"example"}`,
		`{"model":"example","input":"example","store":true}`,
		`{"model":"example","store":false,"previous_response_id":"resp_example"}`,
		`{"model":"example","store":false,"conversation":"conv_example"}`,
		`{"model":"example","store":false,"background":true}`,
		`{"model":"example","store":false,"prompt":{"id":"pmpt_example"}}`,
		`{"model":"example","store":false,"tools":[{"type":"web_search"}]}`,
		`{"model":"example","store":false,"input":[{"type":"item_reference","id":"item_example"}]}`,
	} {
		response := serveGateway(t, server, key, "/v1/responses", body)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "subpool_promotional_stateless_required") {
			t.Fatalf("%s: %d %s", body, response.Code, response.Body.String())
		}
	}
}
