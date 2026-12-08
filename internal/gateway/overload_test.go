package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gesta-run/subpool/internal/adapter"
	"github.com/gesta-run/subpool/internal/credential"
	"github.com/gesta-run/subpool/internal/domain"
)

// These payloads are illustrative and contain no captured account or request data.
const illustrativeOverloadEvent = `{"type":"error","error":{"code":"server_is_overloaded","type":"service_unavailable_error","message":"Illustrative upstream overload"}}`

func TestHTTPOverloadErrorsUseRollingWindow(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		server, st, _, _ := newTestServer(t)
		response := &adapter.Response{Response: &http.Response{
			StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(illustrativeOverloadEvent)),
		}}
		result, retry, complete := server.evaluateResponse(context.Background(), st.route.Key.ID, st.route.Account.ID, response)
		if result != nil || retry != retryProvider5xx || complete || len(st.overloadAccounts) != 1 {
			t.Fatalf("HTTP %d overload = %v, %v, %v, accounts %v", status, result, retry, complete, st.overloadAccounts)
		}
		if len(st.status) != 0 || len(st.healthFailureCodes) != 0 || len(st.availabilityUpdates) != 0 {
			t.Fatalf("HTTP %d overload bypassed the rolling window", status)
		}
	}
}

func TestHTTPNonOverloadResponseIsPreserved(t *testing.T) {
	for _, body := range []string{`{"error":{"code":"invalid_request_error"}}`, "temporarily unavailable", strings.Repeat("x", 70<<10)} {
		response := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(body))}
		if overloadedProviderResponse(response) {
			t.Fatal("unrelated error was classified as overload")
		}
		preserved, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || string(preserved) != body {
			t.Fatalf("error body changed: %v", err)
		}
	}
}

func TestResponsesWebSocketUpgradeRecordsOverload(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, illustrativeOverloadEvent)
	}))
	defer upstream.Close()
	server, st, _, plain := newTestServer(t)
	server.WithResponsesWebSocket(true, false, upstream.URL)
	client, cleanup := dialResponsesWSTestServer(t, server, plain)
	defer cleanup()
	writeResponsesWSMessage(t, client, `{"type":"response.create","model":"gpt-test","input":"hello"}`)
	if event := readResponsesWSMessage(t, client); event["type"] != "error" {
		t.Fatalf("event = %#v", event)
	}
	st.settingsMu.RLock()
	defer st.settingsMu.RUnlock()
	if len(st.overloadAccounts) != 1 || st.overloadAccounts[0] != st.route.Account.ID || len(st.healthFailureCodes) != 0 || len(st.status) != 0 {
		t.Fatalf("upgrade overload accounts = %v, health failures = %v, statuses = %v", st.overloadAccounts, st.healthFailureCodes, st.status)
	}
}

func TestResponsesRecordsOverloadOncePerUpstreamAttempt(t *testing.T) {
	for _, stream := range []bool{true, false} {
		name := "json"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			server, st, provider, plain := newTestServer(t)
			// A repeated error frame still represents one failed upstream attempt.
			body := "data: " + illustrativeOverloadEvent + "\n\ndata: " + illustrativeOverloadEvent + "\n\n"
			provider.responses = []*http.Response{sseResponse(http.StatusOK, body)}
			request := `{"model":"gpt-test","input":"hello","stream":false}`
			if stream {
				request = `{"model":"gpt-test","input":"hello","stream":true}`
			}
			recorder := serveGateway(t, server, plain, "/v1/responses", request)
			if !strings.Contains(recorder.Body.String(), "server_is_overloaded") {
				t.Fatalf("upstream error was lost: %s", recorder.Body.String())
			}
			if len(st.overloadAccounts) != 1 || st.overloadAccounts[0] != st.route.Account.ID {
				t.Fatalf("overload accounts = %v", st.overloadAccounts)
			}
			if len(st.availabilityUpdates) != 0 || len(st.status) != 0 || st.sessionSaved || st.usageCalls != 0 {
				t.Fatal("overload was treated as quota exhaustion, an immediate cooldown, or a successful response")
			}
		})
	}
}

func TestResponsesWebSocketNativeFailsOverEachOverloadedAccount(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if _, _, err = conn.Read(r.Context()); err != nil {
			return
		}
		payload := illustrativeOverloadEvent
		if r.Header.Get("Authorization") == "Bearer final-token" {
			payload = `{"type":"response.completed","response":{"id":"resp-illustrative","usage":{}}}`
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(payload))
	}))
	defer upstream.Close()
	server, st, _, plain := newTestServer(t)
	cipher := server.cipher.(*credential.Cipher)
	st.reassignedAccounts = []domain.ProviderAccount{
		accountWithCipher(t, cipher, "illustrative-second", "second-token"),
		accountWithCipher(t, cipher, "illustrative-final", "final-token"),
	}
	server.WithResponsesWebSocket(true, false, upstream.URL)
	client, cleanup := dialResponsesWSTestServer(t, server, plain)
	defer cleanup()
	writeResponsesWSMessage(t, client, `{"type":"response.create","model":"gpt-test","input":"hello"}`)
	if event := readResponsesWSMessage(t, client); event["type"] != "response.completed" {
		t.Fatalf("event = %#v", event)
	}
	st.settingsMu.RLock()
	defer st.settingsMu.RUnlock()
	if len(st.overloadAccounts) != 2 || st.overloadAccounts[0] != st.route.Account.ID || st.overloadAccounts[1] != "illustrative-second" {
		t.Fatalf("overload accounts = %v", st.overloadAccounts)
	}
	if len(st.status) != 0 || len(st.availabilityUpdates) != 0 {
		t.Fatal("overload immediately changed quota or account status")
	}
}

func TestResponsesWebSocketBridgeRecordsOverload(t *testing.T) {
	server, st, provider, plain := newTestServer(t)
	provider.responses = []*http.Response{sseResponse(http.StatusOK, "data: "+illustrativeOverloadEvent+"\n\n")}
	server.WithResponsesWebSocket(true, true, "")
	client, cleanup := dialResponsesWSTestServer(t, server, plain)
	defer cleanup()
	writeResponsesWSMessage(t, client, `{"type":"response.create","model":"gpt-test","input":"hello"}`)
	if event := readResponsesWSMessage(t, client); event["type"] != "error" {
		t.Fatalf("event = %#v", event)
	}
	st.settingsMu.RLock()
	defer st.settingsMu.RUnlock()
	if len(st.overloadAccounts) != 1 || st.overloadAccounts[0] != st.route.Account.ID {
		t.Fatalf("overload accounts = %v", st.overloadAccounts)
	}
}

func TestResponsesWebSocketOverloadRetryBudget(t *testing.T) {
	for _, test := range []struct {
		name              string
		handshakeFailures int32
		revisit           bool
		want              int32
	}{
		{name: "reject previously tried account", revisit: true, want: 2},
		{name: "limit event retries", want: maxProviderAttempts},
		{name: "include initial handshake attempts", handshakeFailures: 2, want: maxProviderAttempts},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				if attempt <= test.handshakeFailures {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				if _, _, err = conn.Read(r.Context()); err != nil {
					return
				}
				event := illustrativeOverloadEvent
				if attempt > maxProviderAttempts {
					event = `{"type":"response.completed","response":{"id":"resp-illustrative-budget","usage":{}}}`
				}
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(event))
			}))
			defer upstream.Close()
			server, st, _, plain := newTestServer(t)
			cipher := server.cipher.(*credential.Cipher)
			for i := 0; i < maxProviderAttempts; i++ {
				st.reassignedAccounts = append(st.reassignedAccounts, accountWithCipher(t, cipher, fmt.Sprintf("illustrative-budget-%d", i), "illustrative-token"))
			}
			if test.revisit {
				st.reassignedAccounts[1] = st.route.Account
			}
			server.WithResponsesWebSocket(true, false, upstream.URL)
			client, cleanup := dialResponsesWSTestServer(t, server, plain)
			defer cleanup()
			writeResponsesWSMessage(t, client, `{"type":"response.create","model":"gpt-test","input":"hello"}`)
			if event := readResponsesWSMessage(t, client); event["type"] != "error" || calls.Load() != test.want {
				t.Fatalf("event=%v attempts=%d want=%d", event, calls.Load(), test.want)
			}
			for _, excluded := range st.reassignExcludes {
				if len(excluded) == 0 || excluded[0] != st.route.Account.ID {
					t.Fatalf("initial attempt disappeared from retry history: %v", excluded)
				}
			}
		})
	}
}

func TestActiveAccountHonorsEffectiveCooldown(t *testing.T) {
	now := time.Now()
	until := now.Add(30 * time.Minute)
	account := domain.ProviderAccount{Status: domain.AccountActive, HealthStatus: domain.HealthHealthy, CooldownUntil: &until}
	if accountHealthy(account, now) || !accountHealthy(account, until) {
		t.Fatal("routing ignored the independent overload deadline or failed to recover at expiry")
	}
}
