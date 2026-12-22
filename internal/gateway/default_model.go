package gateway

import (
	"encoding/json"
	"net/http"

	"github.com/gesta-run/subpool/internal/adapter"
	"github.com/gesta-run/subpool/internal/domain"
)

// resolveDefaultModel replaces the "default" alias with the configured model and
// reasoning effort before routing, so credits and the pool's existing route run
// the same request. Requests that name a model are returned unchanged.
func resolveDefaultModel(w http.ResponseWriter, route domain.KeyRoute, request adapter.Request) (domain.KeyRoute, adapter.Request, bool) {
	if request.Model != domain.DefaultModelAlias {
		return route, request, true
	}
	choice := route.DefaultModel
	if choice.Model == "" {
		writeOpenAIError(w, http.StatusServiceUnavailable, "no default model is configured", "subpool_default_model_unset")
		return route, request, false
	}
	body, err := applyDefaultModel(request, choice)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error")
		return route, request, false
	}
	request.Model, request.Body = choice.Model, body
	if route.Pool.ChatCredits != nil {
		// The administrator chose this exact model, so credits must not substitute another.
		credits := *route.Pool.ChatCredits
		credits.Models = map[string]string{choice.Model: choice.Model}
		route.Pool.ChatCredits = &credits
	}
	return route, request, true
}

func applyDefaultModel(request adapter.Request, choice domain.DefaultModel) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(request.Body, &fields); err != nil {
		return nil, err
	}
	effort, err := json.Marshal(choice.ReasoningEffort)
	if err != nil {
		return nil, err
	}
	if fields["model"], err = json.Marshal(choice.Model); err != nil {
		return nil, err
	}
	if request.Kind != "responses" {
		fields["reasoning_effort"] = effort
		return json.Marshal(fields)
	}
	reasoning := map[string]json.RawMessage{}
	if raw := fields["reasoning"]; len(raw) != 0 {
		if err = json.Unmarshal(raw, &reasoning); err != nil {
			return nil, err
		}
	}
	if reasoning == nil {
		reasoning = map[string]json.RawMessage{}
	}
	reasoning["effort"] = effort
	if fields["reasoning"], err = json.Marshal(reasoning); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}
