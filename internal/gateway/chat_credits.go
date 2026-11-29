package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"

	"github.com/gesta-run/subpool/internal/adapter"
	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
	"github.com/gesta-run/subpool/internal/store"
)

const chatRouteHeader = "X-Subpool-Chat-Route"

// A successful selection uses the existing provider adapter and usage observer.
// The underlying pool binding is kept for the fallback request.
func (s *Server) callWithPromotionalCredits(w http.ResponseWriter, r *http.Request, route domain.KeyRoute, request adapter.Request) (*adapter.Response, bool) {
	requirePromotion := slices.Contains(route.Key.Scopes, domain.ScopeOpenAIPromotionalChat) ||
		slices.Contains(route.Key.Scopes, domain.ScopeOpenAIPromotionalResponses)
	fallback := func() (*adapter.Response, bool) {
		if requirePromotion {
			writeOpenAIError(w, http.StatusServiceUnavailable, "OpenAI promotional credits are unavailable", "subpool_promotional_credits_unavailable")
			return nil, false
		}
		return s.call(w, r, route, request, "")
	}
	policy := route.Pool.ChatCredits
	if policy == nil || !policy.Enabled || policy.Models[request.Model] == "" {
		return fallback()
	}
	promotionalRequest, err := translatePromotionalRequest(request, policy.Models[request.Model])
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid chat request body", "invalid_request_error")
		return nil, false
	}

	type candidate struct {
		account domain.ProviderAccount
		expires int64
	}
	var candidates []candidate
	for _, id := range policy.AccountIDs {
		account, err := s.store.GetProviderAccount(r.Context(), id)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				break
			}
			continue
		}
		if account.Provider != domain.ProviderOpenAICompatible || account.CredentialType != domain.CredentialAPIKey || !accountHealthy(account, s.now()) {
			continue
		}
		if budget, ok := openaibilling.PromotionalBudget(account.QuotaSnapshot, account.QuotaCheckedAt, account.LastQuotaErrorCode, s.now()); ok {
			candidates = append(candidates, candidate{account, budget.ExpiresAt})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].expires < candidates[j].expires })
	for _, candidate := range candidates {
		response, retry, complete := s.attemptAccountWithPolicy(r, route, promotionalRequest, candidate.account, true)
		if complete {
			if response != nil && response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
				w.Header().Set(chatRouteHeader, "openai-promotional")
			}
			return response, response != nil
		}
		if retry == retryTimeout || retry == retryCanceled {
			writeRetryFailure(w, retry)
			return nil, false
		}
	}
	return fallback()
}

func validPromotionalResponses(body []byte, meta requestMeta) bool {
	if meta.Store == nil || *meta.Store || meta.PreviousResponseID != "" {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return false
	}
	// Hosted configuration or item references can add tools or reuse state not
	// present in the request. Promotional app keys only replay local items.
	for _, name := range []string{"prompt", "conversation", "background", "mcp_servers", "context_management"} {
		if value := fields[name]; len(value) != 0 && string(value) != "null" && (name != "background" || string(value) != "false") {
			return false
		}
	}
	var tools []struct{ Type string }
	if value := fields["tools"]; len(value) != 0 && json.Unmarshal(value, &tools) != nil {
		return false
	}
	for _, tool := range tools {
		if tool.Type != "function" {
			return false
		}
	}
	if input := fields["input"]; len(input) != 0 && input[0] == '[' {
		var items []struct{ Type string }
		if json.Unmarshal(input, &items) != nil {
			return false
		}
		for _, item := range items {
			switch item.Type {
			case "", "message", "reasoning", "function_call", "function_call_output":
			default:
				return false
			}
		}
	}
	return true
}

func translatePromotionalRequest(request adapter.Request, model string) (adapter.Request, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(request.Body, &fields); err != nil {
		return adapter.Request{}, err
	}
	if fields == nil {
		return adapter.Request{}, errors.New("chat body must be an object")
	}
	fields["model"], _ = json.Marshal(model)
	delete(fields, "temperature")
	delete(fields, "top_p")
	delete(fields, "top_k")
	delete(fields, "enable_thinking")
	delete(fields, "thinking")
	delete(fields, "thinking_budget")
	switch request.Kind {
	case "chat_completions":
		if maximum, exists := fields["max_tokens"]; exists && fields["max_completion_tokens"] == nil {
			fields["max_completion_tokens"] = maximum
		}
		delete(fields, "max_tokens")
		if fields["reasoning_effort"] == nil {
			fields["reasoning_effort"] = json.RawMessage(`"low"`)
		}
	case "responses":
		if fields["reasoning"] == nil {
			fields["reasoning"] = json.RawMessage(`{"effort":"low"}`)
		}
	}
	body, err := json.Marshal(fields)
	request.Model, request.Body = model, body
	return request, err
}

func promotionalCreditsRejected(response *http.Response) bool {
	if response.StatusCode == http.StatusPaymentRequired {
		return true
	}
	if response.StatusCode != http.StatusTooManyRequests && response.StatusCode != http.StatusForbidden {
		return false
	}
	original := response.Body
	prefix, err := io.ReadAll(io.LimitReader(original, 64<<10))
	response.Body = &replayReadCloser{Reader: io.MultiReader(bytes.NewReader(prefix), original), closer: original}
	if err != nil {
		return false
	}
	var payload struct {
		Error struct{ Code, Type string }
	}
	if json.Unmarshal(prefix, &payload) != nil {
		return false
	}
	for _, value := range []string{payload.Error.Code, payload.Error.Type} {
		switch value {
		case "insufficient_quota", "billing_hard_limit_reached", "billing_not_active":
			return true
		}
	}
	return false
}
