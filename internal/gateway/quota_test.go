package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/auth"
	"github.com/gesta-run/subpool/internal/credential"
	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/store"
)

func newQuotaTestServer(t *testing.T, st *fakeStore, now time.Time) (*Server, *http.ServeMux) {
	t.Helper()
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, auth.NewAPIKeys([]byte("hmac-key")), cipher, &fakeProvider{}, nil)
	srv.now = func() time.Time { return now }
	mux := http.NewServeMux()
	srv.Register(mux)
	return srv, mux
}

func TestHandleQuotaRequiresAuthAndEnforcesPromotionalScopes(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	t.Run("missing auth header", func(t *testing.T) {
		st := &fakeStore{}
		_, mux := newQuotaTestServer(t, st, now)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("invalid api key", func(t *testing.T) {
		st := &fakeStore{resolveErr: store.ErrNotFound}
		_, mux := newQuotaTestServer(t, st, now)
		req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
		req.Header.Set("Authorization", "Bearer sk-invalid")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	for _, scope := range []string{domain.ScopeOpenAIPromotionalChat, domain.ScopeOpenAIPromotionalResponses} {
		t.Run("promotional scope denied "+scope, func(t *testing.T) {
			st := &fakeStore{
				route: domain.KeyRoute{
					Key:  domain.APIKey{ID: "key-1", Scopes: []string{scope}},
					Pool: domain.Pool{ID: "pool-1", Name: "promo", Provider: domain.ProviderMixed},
				},
			}
			_, mux := newQuotaTestServer(t, st, now)
			req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
			req.Header.Set("Authorization", "Bearer sk-promo")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}

	for _, scopes := range [][]string{nil, {"*"}, {"responses"}, {"models"}} {
		t.Run("standard scopes allowed", func(t *testing.T) {
			st := &fakeStore{
				route: domain.KeyRoute{
					Key:  domain.APIKey{ID: "key-1", KeyHint: "sk-...1234", Scopes: scopes},
					Pool: domain.Pool{ID: "pool-1", Name: "codex-team", Provider: domain.ProviderCodex},
				},
			}
			_, mux := newQuotaTestServer(t, st, now)
			req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
			req.Header.Set("Authorization", "Bearer sk-valid")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("scopes=%v status = %d, want 200, body=%s", scopes, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandleQuotaAggregatesCodexPoolAndAnonymizesAccounts(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	freshChecked := now.Add(-2 * time.Minute)
	staleChecked := now.Add(-30 * time.Minute)
	cooldownUntil := now.Add(20 * time.Minute)
	reset1 := now.Add(2 * time.Hour).Unix()
	reset2 := now.Add(1 * time.Hour).Unix()
	weeklyReset1 := now.Add(72 * time.Hour).Unix()
	weeklyReset2 := now.Add(48 * time.Hour).Unix()

	acc1 := domain.ProviderAccount{
		ID:                   "acct-secret-1",
		Provider:             domain.ProviderCodex,
		CredentialType:       domain.CredentialSubscription,
		DisplayName:          "Secret Corporate Account 1",
		Email:                "secret-owner-1@corp.example",
		CredentialCiphertext: []byte("super-secret-ciphertext"),
		Status:               domain.AccountActive,
		HealthStatus:         domain.HealthHealthy,
		QuotaCheckedAt:       &freshChecked,
		QuotaSnapshot: json.RawMessage(`{
			"plan_type": "pro",
			"usage_allowed": true,
			"five_hour": {"used_percent": 20, "remaining_percent": 80, "window_seconds": 18000, "reset_at": ` + jsonInt(reset1) + `},
			"weekly": {"used_percent": 40, "remaining_percent": 60, "window_seconds": 604800, "reset_at": ` + jsonInt(weeklyReset1) + `},
			"credits": {"has_credits": true, "unlimited": false, "balance": "12.5"}
		}`),
	}
	acc2 := domain.ProviderAccount{
		ID:                 "acct-secret-2",
		Provider:           domain.ProviderCodex,
		CredentialType:     domain.CredentialSubscription,
		DisplayName:        "Secret Corporate Account 2",
		Email:              "secret-owner-2@corp.example",
		Status:             domain.AccountCoolingDown,
		HealthStatus:       domain.HealthHealthy,
		CooldownUntil:      &cooldownUntil,
		QuotaCheckedAt:     &staleChecked,
		LastQuotaErrorCode: "quota_probe_rate_limited",
		QuotaSnapshot: json.RawMessage(`{
			"plan_type": "plus",
			"usage_allowed": false,
			"five_hour": {"used_percent": 100, "remaining_percent": 0, "window_seconds": 18000, "reset_at": ` + jsonInt(reset2) + `},
			"weekly": {"used_percent": 60, "remaining_percent": 40, "window_seconds": 604800, "reset_at": ` + jsonInt(weeklyReset2) + `},
			"credits": {"has_credits": false, "unlimited": false, "balance": "0"}
		}`),
	}

	st := &fakeStore{
		route: domain.KeyRoute{
			Key: domain.APIKey{
				ID:        "key-emp-1",
				KeyHint:   "sk-...abcd",
				RateLimit: 60,
				Scopes:    []string{"responses"},
			},
			Pool: domain.Pool{
				ID:       "pool-codex",
				Name:     "Codex Team Pool",
				Provider: domain.ProviderCodex,
			},
			Account:           acc1,
			MembershipEnabled: true,
		},
		quotaAccounts:    []domain.ProviderAccount{acc1, acc2},
		usageTotalsToday: domain.UsageTotals{InputTokens: 1200, OutputTokens: 300},
		usageTotalsTotal: domain.UsageTotals{InputTokens: 50000, OutputTokens: 12000},
	}

	_, mux := newQuotaTestServer(t, st, now)
	req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
	req.Header.Set("Authorization", "Bearer sk-employee")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	body := rec.Body.String()
	for _, forbidden := range []string{"acct-secret-1", "acct-secret-2", "Secret Corporate", "secret-owner-1", "secret-owner-2", "super-secret-ciphertext"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("quota response leaked upstream identifier %q: %s", forbidden, body)
		}
	}

	var resp quotaResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Object != "subpool.quota" {
		t.Fatalf("object = %q", resp.Object)
	}
	if resp.Pool.AccountsTotal != 2 || resp.Pool.AccountsAvailable != 1 || resp.Pool.AccountsWithQuota != 2 {
		t.Fatalf("pool summary = %#v", resp.Pool)
	}
	if !resp.Quota.UsageAllowed {
		t.Fatalf("expected pool usage_allowed = true")
	}
	if len(resp.Quota.PlanTypes) != 2 || resp.Quota.PlanTypes[0] != "plus" || resp.Quota.PlanTypes[1] != "pro" {
		t.Fatalf("plan_types = %#v", resp.Quota.PlanTypes)
	}
	if resp.Quota.FiveHour == nil || resp.Quota.FiveHour.UsedPercent != 60 || resp.Quota.FiveHour.RemainingPercent != 40 || resp.Quota.FiveHour.ResetAt != reset2 || resp.Quota.FiveHour.AccountsReporting != 2 {
		t.Fatalf("five_hour = %#v", resp.Quota.FiveHour)
	}
	if resp.Quota.Weekly == nil || resp.Quota.Weekly.UsedPercent != 50 || resp.Quota.Weekly.RemainingPercent != 50 || resp.Quota.Weekly.ResetAt != weeklyReset2 || resp.Quota.Weekly.AccountsReporting != 2 {
		t.Fatalf("weekly = %#v", resp.Quota.Weekly)
	}
	if resp.Quota.Credits == nil || !resp.Quota.Credits.HasCredits || resp.Quota.Credits.Remaining != 12.5 {
		t.Fatalf("credits = %#v", resp.Quota.Credits)
	}
	if resp.APIKey.Usage.Today.InputTokens != 1200 || resp.APIKey.Usage.Total.OutputTokens != 12000 {
		t.Fatalf("api_key.usage = %#v", resp.APIKey.Usage)
	}
	if resp.AssignedAccount == nil || !resp.AssignedAccount.Available || resp.AssignedAccount.Stale || resp.AssignedAccount.PlanType != "pro" || resp.AssignedAccount.FiveHour == nil || resp.AssignedAccount.FiveHour.UsedPercent != 20 {
		t.Fatalf("assigned_account = %#v", resp.AssignedAccount)
	}
}

func TestHandleQuotaSupportsMixedCopilotOpenAIBillingAndBailian(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	checked := now.Add(-1 * time.Minute)
	reset := now.Add(24 * time.Hour).Unix()
	expires := now.Add(10 * 24 * time.Hour).Unix()

	copilotAcc := domain.ProviderAccount{
		ID:             "acct-copilot",
		Provider:       domain.ProviderCopilot,
		CredentialType: domain.CredentialSubscription,
		Status:         domain.AccountActive,
		HealthStatus:   domain.HealthHealthy,
		QuotaCheckedAt: &checked,
		QuotaSnapshot: json.RawMessage(`{
			"plan_type": "business",
			"usage_allowed": true,
			"credits": {"used": 100, "entitlement": 400, "remaining": 300, "remaining_percent": 75, "unlimited": false, "reset_at": ` + jsonInt(reset) + `}
		}`),
	}
	openaiAcc := domain.ProviderAccount{
		ID:             "acct-openai",
		Provider:       domain.ProviderOpenAICompatible,
		CredentialType: domain.CredentialAPIKey,
		Status:         domain.AccountActive,
		HealthStatus:   domain.HealthHealthy,
		QuotaCheckedAt: &checked,
		QuotaSnapshot: json.RawMessage(`{
			"plan_type": "openai_api_credits",
			"balance": {"granted_usd": 200, "used_usd": 50.5, "remaining_usd": 149.5, "expires_at": ` + jsonInt(expires) + `, "estimated": true}
		}`),
	}
	bailianAcc := domain.ProviderAccount{
		ID:             "acct-bailian",
		Provider:       domain.ProviderOpenAICompatible,
		CredentialType: domain.CredentialAPIKey,
		Status:         domain.AccountActive,
		HealthStatus:   domain.HealthHealthy,
		QuotaCheckedAt: &checked,
		QuotaSnapshot: json.RawMessage(`{
			"plan_type": "bailian_token_plan",
			"five_hour": {"used_percent": 10, "remaining_percent": 90, "window_seconds": 18000, "reset_at": ` + jsonInt(reset) + `},
			"monthly": {"used_percent": 25, "remaining_percent": 75, "window_seconds": 2592000, "reset_at": ` + jsonInt(expires) + `}
		}`),
	}

	st := &fakeStore{
		route: domain.KeyRoute{
			Key:               domain.APIKey{ID: "key-mixed", KeyHint: "sk-...mix"},
			Pool:              domain.Pool{ID: "pool-mixed", Name: "Mixed", Provider: domain.ProviderMixed},
			Account:           copilotAcc,
			MembershipEnabled: true,
		},
		quotaAccounts: []domain.ProviderAccount{copilotAcc, openaiAcc, bailianAcc},
	}

	_, mux := newQuotaTestServer(t, st, now)
	req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
	req.Header.Set("Authorization", "Bearer sk-mixed")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp quotaResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Quota.CopilotCredits == nil || resp.Quota.CopilotCredits.Remaining != 300 || resp.Quota.CopilotCredits.RemainingPercent != 75 {
		t.Fatalf("copilot_credits = %#v", resp.Quota.CopilotCredits)
	}
	if resp.Quota.OpenAIAPICredits == nil || resp.Quota.OpenAIAPICredits.RemainingUSD != 149.5 || !resp.Quota.OpenAIAPICredits.Estimated {
		t.Fatalf("openai_api_credits = %#v", resp.Quota.OpenAIAPICredits)
	}
	if resp.Quota.Monthly == nil || resp.Quota.Monthly.UsedPercent != 25 || resp.Quota.Monthly.RemainingPercent != 75 {
		t.Fatalf("monthly = %#v", resp.Quota.Monthly)
	}
}

func TestHandleQuotaReturns503OnStoreErrors(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name string
		st   *fakeStore
	}{
		{
			name: "quota accounts error",
			st: &fakeStore{
				route:            domain.KeyRoute{Key: domain.APIKey{ID: "k1"}, Pool: domain.Pool{ID: "p1"}},
				quotaAccountsErr: errors.New("db down"),
			},
		},
		{
			name: "usage totals error",
			st: &fakeStore{
				route:          domain.KeyRoute{Key: domain.APIKey{ID: "k1"}, Pool: domain.Pool{ID: "p1"}},
				usageTotalsErr: errors.New("db down"),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, mux := newQuotaTestServer(t, tc.st, now)
			req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota", nil)
			req.Header.Set("Authorization", "Bearer sk-valid")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", rec.Code)
			}
		})
	}
}

func TestHandleQuotaHTTPQuotaFormatForT3Code(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	checked := now.Add(-2 * time.Minute)
	sessionReset := now.Add(2 * time.Hour)
	weeklyReset := now.Add(48 * time.Hour)
	exhaustedReset := now.Add(24 * time.Hour)
	creditsExpiry := now.Add(720 * time.Hour)

	account := func(id, provider, name, snapshot string) domain.ProviderAccount {
		return domain.ProviderAccount{
			ID:             id,
			Provider:       provider,
			DisplayName:    name,
			Email:          id + "@corp.example",
			Status:         domain.AccountActive,
			HealthStatus:   domain.HealthHealthy,
			QuotaCheckedAt: &checked,
			QuotaSnapshot:  json.RawMessage(snapshot),
		}
	}
	exhausted := account("acct-secret-1", domain.ProviderCodex, "Team A", `{
		"plan_type": "prolite",
		"usage_allowed": false,
		"weekly": {"used_percent": 100, "window_seconds": 604800, "reset_at": `+jsonInt(exhaustedReset.Unix())+`}
	}`)
	healthy := account("acct-secret-2", domain.ProviderCodex, "Team B", `{
		"plan_type": "pro",
		"usage_allowed": true,
		"five_hour": {"used_percent": 20, "window_seconds": 18000, "reset_at": `+jsonInt(sessionReset.Unix())+`},
		"weekly": {"used_percent": 30, "window_seconds": 604800, "reset_at": `+jsonInt(weeklyReset.Unix())+`}
	}`)
	credits := account("acct-secret-3", domain.ProviderOpenAICompatible, "API", `{
		"plan_type": "openai_api_credits",
		"balance": {"granted_usd": 100, "used_usd": 25, "remaining_usd": 75, "expires_at": `+jsonInt(creditsExpiry.Unix())+`}
	}`)

	disabled := account("acct-secret-4", domain.ProviderCodex, "Team D", string(healthy.QuotaSnapshot))
	disabled.Status = domain.AccountDisabled

	st := &fakeStore{
		route: domain.KeyRoute{
			Key:               domain.APIKey{ID: "key-1", KeyHint: "sk-...1234", Scopes: []string{"responses"}},
			Pool:              domain.Pool{ID: "pool-codex", Name: "Codex Team", Provider: domain.ProviderCodex},
			Account:           healthy,
			MembershipEnabled: true,
		},
	}
	_, mux := newQuotaTestServer(t, st, now)

	exhaustedWindow := httpQuotaWindow{ID: "1:weekly", Kind: "weekly", Label: "Team A · Pro $100 · Weekly", UsedPercent: 100, ResetsAt: exhaustedReset.Format(time.RFC3339)}
	for _, tc := range []struct {
		name     string
		accounts []domain.ProviderAccount
		company  []domain.ProviderAccount
		want     []httpQuotaAccount
	}{
		{
			name:     "lists available accounts before unavailable ones",
			accounts: []domain.ProviderAccount{exhausted, healthy, credits},
			want: []httpQuotaAccount{
				{ID: "available", Label: "Available (2)", Windows: []httpQuotaWindow{
					{ID: "2:five_hour", Kind: "session", Label: "Team B · Pro $200 · 5-hour", UsedPercent: 20, ResetsAt: sessionReset.Format(time.RFC3339)},
					{ID: "2:weekly", Kind: "weekly", Label: "Team B · Pro $200 · Weekly", UsedPercent: 30, ResetsAt: weeklyReset.Format(time.RFC3339)},
					{ID: "3:openai_api_credits", Kind: "other", Label: "API · API credits · expires 2027-01-21", UsedPercent: 25},
				}},
				{ID: "unavailable", Label: "Unavailable (1)", Windows: []httpQuotaWindow{exhaustedWindow}},
			},
		},
		{
			name:     "shows when nothing is available",
			accounts: []domain.ProviderAccount{exhausted},
			want: []httpQuotaAccount{
				{ID: "available", Label: "Available (0)", Windows: []httpQuotaWindow{}},
				{ID: "unavailable", Label: "Unavailable (1)", Windows: []httpQuotaWindow{exhaustedWindow}},
			},
		},
		{
			name:     "separates company accounts outside the pool and hides disabled ones",
			accounts: []domain.ProviderAccount{exhausted},
			company:  []domain.ProviderAccount{credits, disabled, exhausted},
			want: []httpQuotaAccount{
				{ID: "available", Label: "Available (0)", Windows: []httpQuotaWindow{}},
				{ID: "unavailable", Label: "Unavailable (1)", Windows: []httpQuotaWindow{exhaustedWindow}},
				{ID: "not_in_pool", Label: "Not in your pool (1)", Windows: []httpQuotaWindow{
					{ID: "2:openai_api_credits", Kind: "other", Label: "API · API credits · expires 2027-01-21", UsedPercent: 25},
				}},
			},
		},
		{name: "returns an empty list without accounts", want: []httpQuotaAccount{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.quotaAccounts, st.companyAccounts = tc.accounts, tc.company
			req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota?format=http-quota", nil)
			req.Header.Set("Authorization", "Bearer sk-employee")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
			if body := rec.Body.String(); strings.Contains(body, "acct-secret") || strings.Contains(body, "@corp.example") {
				t.Fatalf("http-quota response leaked an upstream ID or email: %s", body)
			}
			var got httpQuotaResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if want := (httpQuotaResponse{Version: 1, Accounts: tc.want}); !reflect.DeepEqual(got, want) {
				t.Fatalf("response = %#v, want %#v", got, want)
			}
		})
	}

	t.Run("company accounts error returns 503", func(t *testing.T) {
		st.companyAccountsErr = errors.New("db down")
		defer func() { st.companyAccountsErr = nil }()
		req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota?format=http-quota", nil)
		req.Header.Set("Authorization", "Bearer sk-employee")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("invalid format returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/subpool/quota?format=unknown", nil)
		req.Header.Set("Authorization", "Bearer sk-employee")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})
}

func TestHTTPQuotaAccountName(t *testing.T) {
	for _, tc := range []struct {
		provider, plan, want string
	}{
		{domain.ProviderCodex, "plus", "Team A · Plus $20"},
		{domain.ProviderCodex, "prolite", "Team A · Pro $100"},
		{domain.ProviderCodex, "pro", "Team A · Pro $200"},
		{domain.ProviderCodex, "promax", "Team A · Pro $500"},
		{domain.ProviderCodex, "business", "Team A · business"},
		{domain.ProviderCodex, "", "Team A"},
		{"", "pro", "Team A · Pro $200"},
		{domain.ProviderCopilot, "pro", "Team A"},
	} {
		account := domain.ProviderAccount{Provider: tc.provider, DisplayName: "Team A"}
		if got := httpQuotaAccountName(account, tc.plan); got != tc.want {
			t.Errorf("provider %q plan %q: got %q, want %q", tc.provider, tc.plan, got, tc.want)
		}
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
