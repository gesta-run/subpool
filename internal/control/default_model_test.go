package control

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gesta-run/subpool/internal/domain"
)

func TestDefaultModelSettings(t *testing.T) {
	server, st, _ := newControlServer(t)
	mux := http.NewServeMux()
	server.Register(mux)
	cookie := loginCookie(t, mux)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		return recorder
	}
	const globalPath, keyPath = "/api/v1/settings/default-model", "/api/v1/api-keys/key-example/default-model"
	want := domain.DefaultModel{Model: "gpt-example", ReasoningEffort: "high"}
	if response := call(http.MethodPut, globalPath, `{"model":"gpt-example","reasoning_effort":"high"}`); response.Code != http.StatusOK || st.settings.DefaultModel != want {
		t.Fatalf("default model not saved: %d %s", response.Code, response.Body.String())
	}
	if response := call(http.MethodPut, "/api/v1/settings", `{"max_api_keys_per_account":5}`); response.Code != http.StatusOK || st.settings.DefaultModel != want {
		t.Fatalf("a capacity update changed the default model: %s", response.Body.String())
	}
	if response := call(http.MethodGet, "/api/v1/settings", ""); !strings.Contains(response.Body.String(), `"default_model":{"model":"gpt-example","reasoning_effort":"high"}`) {
		t.Fatalf("default model not exposed: %s", response.Body.String())
	}
	for _, body := range []string{`{}`, `{"model":"default","reasoning_effort":"high"}`, `{"model":"gpt-example"}`} {
		if response := call(http.MethodPut, globalPath, body); response.Code != http.StatusBadRequest || st.settings.DefaultModel != want {
			t.Fatalf("%s: status=%d settings=%+v", body, response.Code, st.settings.DefaultModel)
		}
	}
	if response := call(http.MethodPut, keyPath, `{"model":"gpt-example","reasoning_effort":"low"}`); response.Code != http.StatusOK || st.keyDefaultModels["key-example"].ReasoningEffort != "low" {
		t.Fatalf("key override not saved: %d %s", response.Code, response.Body.String())
	}
	if response := call(http.MethodPut, keyPath, `{"model":"gpt-example"}`); response.Code != http.StatusBadRequest {
		t.Fatalf("incomplete override accepted: %d", response.Code)
	}
	if response := call(http.MethodPut, keyPath, `{"model":"","reasoning_effort":""}`); response.Code != http.StatusOK || st.keyDefaultModels["key-example"] != (domain.DefaultModel{}) {
		t.Fatalf("key override not cleared: %d %s", response.Code, response.Body.String())
	}
}
