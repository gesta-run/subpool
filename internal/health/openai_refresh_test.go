package health

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
	"github.com/gesta-run/subpool/internal/provider/openaicompat"
)

func pollingCredentials() openaibilling.Credentials {
	return openaibilling.Credentials{AdminKey: "sk-admin-example", OrganizationID: "org-example", GrantAmount: 50, GrantStartAt: 1800000000, GrantExpiresAt: 1800600000}
}

func TestBillingCachePreservesTimestampAndManualRefresh(t *testing.T) {
	now := time.Unix(1800200000, 0)
	checked := now.Add(-20 * time.Minute)
	snapshot := json.RawMessage(`{"plan_type":"openai_api_credits","balance":{"estimated":true,"remaining_usd":37.5}}`)
	credentials := pollingCredentials()
	raw, _ := json.Marshal(openaicompat.Credentials{BaseURL: "https://api.openai.com/v1", APIKey: "example", OpenAIBilling: &credentials})
	st := &quotaFailureStore{account: domain.ProviderAccount{ID: "example", Provider: domain.ProviderOpenAICompatible, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy, QuotaSnapshot: snapshot, QuotaCheckedAt: &checked}}
	c := NewChecker(st, testCipher{plaintext: raw}, nil, testCompatible{status: 200})
	c.now = func() time.Time { return now }
	c.openaiBalance = balanceProbe{}
	result := c.Check(context.Background(), st.account)
	if !result.QuotaSkipped || len(result.QuotaSnapshot) != 0 {
		t.Fatal("fresh Costs snapshot was unnecessarily fetched")
	}
	if err := c.persist(context.Background(), st.account.ID, result); err != nil {
		t.Fatal(err)
	}
	if !st.account.QuotaCheckedAt.Equal(checked) || string(st.account.QuotaSnapshot) != string(snapshot) {
		t.Fatal("skipped poll changed the saved snapshot or fetch time")
	}
	if result = c.check(context.Background(), st.account, true); result.QuotaSkipped || len(result.QuotaSnapshot) == 0 {
		t.Fatal("manual refresh did not bypass the normal cache interval")
	}
}

func TestBillingRateLimitBackoffRespectsServerAndCredentialChanges(t *testing.T) {
	now := time.Unix(1800200000, 0)
	c := NewChecker(nil, nil, nil, nil)
	c.now = func() time.Time { return now }
	account := domain.ProviderAccount{ID: "example", LastQuotaErrorCode: "quota_probe_rate_limited"}
	credentials := pollingCredentials()
	for _, delay := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour} {
		if !c.claimBillingPoll(account, credentials, false) {
			t.Fatal("due poll was skipped")
		}
		c.finishBillingPoll(account.ID, credentials, &openaibilling.RateLimitError{Code: "rate_limit_exceeded"})
		if c.claimBillingPoll(account, credentials, true) {
			t.Fatal("manual refresh bypassed rate-limit backoff")
		}
		now = now.Add(delay)
	}
	if !c.claimBillingPoll(account, credentials, false) {
		t.Fatal("backoff never recovered")
	}
	c.finishBillingPoll(account.ID, credentials, &openaibilling.RateLimitError{RetryAfter: 6 * time.Hour})
	now = now.Add(5 * time.Hour)
	if c.claimBillingPoll(account, credentials, true) {
		t.Fatal("Retry-After was ignored")
	}
	credentials.AdminKey = "sk-admin-replacement"
	if !c.claimBillingPoll(account, credentials, true) {
		t.Fatal("replaced credentials inherited the old backoff")
	}
	c.finishBillingPoll(account.ID, credentials, nil)
	if c.billingPolls[account.ID].backoff != 0 {
		t.Fatal("successful refresh did not reset backoff")
	}
}

func TestBillingAccountsRecoverAutomaticallyWithoutSharingTheirBackoff(t *testing.T) {
	now := time.Unix(1800200000, 0)
	checker := NewChecker(nil, nil, nil, nil)
	checker.now = func() time.Time { return now }
	checker.openaiBalance = balanceProbe{err: &openaibilling.RateLimitError{Code: "rate_limit_exceeded"}}
	first := pollingCredentials()
	second := first
	second.OrganizationID = "org-another-example"
	second.AdminKey = "sk-admin-another-example"
	firstAccount := domain.ProviderAccount{ID: "first"}
	secondAccount := domain.ProviderAccount{ID: "second"}
	check := func(account domain.ProviderAccount, credentials *openaibilling.Credentials) Result {
		return checker.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: credentials}, account, false)
	}

	if result := check(firstAccount, &first); result.QuotaErrorCode != "quota_probe_rate_limited" {
		t.Fatal("first request did not report rate limiting")
	}
	if result := check(secondAccount, &second); !result.QuotaSkipped {
		t.Fatal("a second account made a burst request")
	}
	now = now.Add(billingRequestSpacing)
	if result := check(secondAccount, &second); result.QuotaErrorCode != "quota_probe_rate_limited" {
		t.Fatal("a rate limit for the first organization blocked another organization's turn")
	}
	if result := check(firstAccount, &first); !result.QuotaSkipped {
		t.Fatal("a scheduled check bypassed the first organization's backoff")
	}

	checker.openaiBalance = balanceProbe{}
	now = now.Add(openaibilling.RefreshInterval - billingRequestSpacing)
	if result := check(firstAccount, &first); result.QuotaSkipped || result.QuotaErrorCode != "" || len(result.QuotaSnapshot) == 0 {
		t.Fatal("first organization did not recover with the saved Admin key")
	}
	now = now.Add(billingRequestSpacing)
	if result := check(secondAccount, &second); result.QuotaSkipped || result.QuotaErrorCode != "" || len(result.QuotaSnapshot) == 0 {
		t.Fatal("second organization did not recover with the saved Admin key")
	}
}

func TestConcurrentBillingPollsShareOneRequest(t *testing.T) {
	c := NewChecker(nil, nil, nil, nil)
	var group sync.WaitGroup
	results := make(chan bool, 20)
	for i := 0; i < cap(results); i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			id := "first"
			if i%2 == 0 {
				id = "second"
			}
			results <- c.claimBillingPoll(domain.ProviderAccount{ID: id}, pollingCredentials(), true)
		}()
	}
	group.Wait()
	close(results)
	claimed := 0
	for ok := range results {
		if ok {
			claimed++
		}
	}
	if claimed != 1 {
		t.Fatalf("concurrent requests claimed %d reads", claimed)
	}
}

func TestSkippedBackoffPreservesQuotaErrorAndModelHealth(t *testing.T) {
	now := time.Unix(1800200000, 0)
	credentials := pollingCredentials()
	raw, _ := json.Marshal(openaicompat.Credentials{BaseURL: "https://api.openai.com/v1", APIKey: "example", OpenAIBilling: &credentials})
	st := &quotaFailureStore{account: domain.ProviderAccount{ID: "example", Provider: domain.ProviderOpenAICompatible, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy}}
	c := NewChecker(st, testCipher{plaintext: raw}, nil, testCompatible{status: 200})
	c.now = func() time.Time { return now }
	c.openaiBalance = balanceProbe{err: &openaibilling.RateLimitError{Code: "rate_limit_exceeded", RetryAfter: time.Hour}}
	result := c.Check(context.Background(), st.account)
	if result.QuotaErrorCode != "quota_probe_rate_limited" || result.HealthStatus != domain.HealthHealthy || result.AuthFailed || result.Failure {
		t.Fatalf("rate limit changed inference health: %+v", result)
	}
	if err := c.persist(context.Background(), st.account.ID, result); err != nil {
		t.Fatal(err)
	}
	result = c.Check(context.Background(), st.account)
	if !result.QuotaSkipped {
		t.Fatal("rate-limited request was repeated during backoff")
	}
	if err := c.persist(context.Background(), st.account.ID, result); err != nil {
		t.Fatal(err)
	}
	if st.quotaError != "quota_probe_rate_limited" || st.account.Status != domain.AccountActive {
		t.Fatal("skipped poll erased the error or disabled routing")
	}
}

type scheduledBillingStore struct{ quotaFailureStore }

func (s *scheduledBillingStore) ClaimProviderHealthChecks(context.Context, int, time.Time, time.Time) ([]domain.ProviderAccount, error) {
	// Match the real claim query: it intentionally returns no quota fields.
	return []domain.ProviderAccount{{ID: s.account.ID, Provider: s.account.Provider, Status: s.account.Status}}, nil
}

func TestScheduledBillingReadsSavedQuotaBeforePolling(t *testing.T) {
	now := time.Unix(1800200000, 0)
	checked := now.Add(-20 * time.Minute)
	credentials := pollingCredentials()
	raw, _ := json.Marshal(openaicompat.Credentials{BaseURL: "https://api.openai.com/v1", APIKey: "example", OpenAIBilling: &credentials})
	snapshot := json.RawMessage(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5}}`)
	st := &scheduledBillingStore{quotaFailureStore{account: domain.ProviderAccount{ID: "example", Provider: domain.ProviderOpenAICompatible, Status: domain.AccountActive, QuotaCheckedAt: &checked, QuotaSnapshot: snapshot}}}
	c := NewChecker(st, testCipher{plaintext: raw}, nil, testCompatible{status: 200})
	c.now = func() time.Time { return now }
	// Any unexpected billing read would persist this error instead of using cache.
	c.openaiBalance = balanceProbe{err: openaibilling.ErrUnavailable}
	c.runBatch(context.Background())
	if st.quotaError != "" || st.healthUpdates != 1 || !st.account.QuotaCheckedAt.Equal(checked) || string(st.account.QuotaSnapshot) != string(snapshot) {
		t.Fatal("scheduled cache failed or changed the last successful snapshot")
	}
}

type grantBalanceProbe struct {
	calls          []openaibilling.Credentials
	grantErr       error
	grantRemaining float64
}

func (p *grantBalanceProbe) Usage(_ context.Context, c openaibilling.Credentials) (openaibilling.Snapshot, error) {
	p.calls = append(p.calls, c)
	snapshot := openaibilling.Snapshot{PlanType: openaibilling.PlanType}
	if c.AdminKey != "" {
		snapshot.Balance = openaibilling.Balance{
			Granted: c.GrantAmount, GrantStartAt: c.GrantStartAt, ExpiresAt: c.GrantExpiresAt,
			Remaining: 37.5, Estimated: true,
		}
		return snapshot, nil
	}
	snapshot.Balance.Remaining = p.grantRemaining
	return snapshot, p.grantErr
}

func TestExhaustedCostsEstimateChecksCreditGrants(t *testing.T) {
	now := time.Unix(1800200000, 0)
	for _, tc := range []struct {
		name           string
		status         string
		session        string
		grantErr       error
		grantRemaining float64
		wantCalls      int
		verified       bool
	}{
		{"active", domain.AccountActive, "browser-session", nil, 0, 1, false},
		{"no browser auth", domain.AccountExhausted, "", nil, 0, 1, false},
		{"expired browser auth", domain.AccountExhausted, "browser-session", openaibilling.ErrAuthorizationExpired, 0, 2, false},
		{"confirmed zero", domain.AccountExhausted, "browser-session", nil, 0, 2, true},
		{"overage with no remaining credits", domain.AccountExhausted, "browser-session", nil, -1.25, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credentials := pollingCredentials()
			credentials.GrantSessionKey = tc.session
			c := NewChecker(nil, nil, nil, nil)
			c.now = func() time.Time { return now }
			probe := &grantBalanceProbe{grantErr: tc.grantErr, grantRemaining: tc.grantRemaining}
			c.openaiBalance = probe
			account := domain.ProviderAccount{ID: "example", Status: tc.status}
			result := c.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: &credentials}, account, true)
			var snapshot openaibilling.Snapshot
			if err := json.Unmarshal(result.QuotaSnapshot, &snapshot); err != nil {
				t.Fatal(err)
			}
			if len(probe.calls) != tc.wantCalls || (snapshot.GrantDepletedAt == now.Unix()) != tc.verified {
				t.Fatalf("unexpected verification: calls=%d, verified_at=%d", len(probe.calls), snapshot.GrantDepletedAt)
			}
			if tc.wantCalls == 2 && (probe.calls[1].AdminKey != "" || probe.calls[1].SessionKey != tc.session || probe.calls[1].OrganizationID != credentials.OrganizationID) {
				t.Fatal("verification did not use the separate browser authorization")
			}
			if result.UsageAllowed != nil || result.QuotaErrorCode != "" || snapshot.Balance.Remaining != 37.5 {
				t.Fatal("verification changed routing or replaced the Costs estimate")
			}
			if tc.verified {
				account.QuotaSnapshot = result.QuotaSnapshot
				now = now.Add(billingRequestSpacing)
				c.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: &credentials}, account, true)
				if len(probe.calls) != 3 {
					t.Fatal("a verified grant triggered another dashboard query")
				}
				credentials.GrantStartAt = credentials.GrantExpiresAt
				credentials.GrantExpiresAt += int64((24 * time.Hour).Seconds())
				account.Status = domain.AccountActive
				now = now.Add(billingRequestSpacing)
				renewed := c.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: &credentials}, account, true)
				var next openaibilling.Snapshot
				if err := json.Unmarshal(renewed.QuotaSnapshot, &next); err != nil || next.GrantDepletedAt != 0 {
					t.Fatal("renewed grant inherited the old depletion")
				}
			}
		})
	}
}

func TestLaggingCostsCannotRaiseSameGrantBalance(t *testing.T) {
	credentials := pollingCredentials()
	c := NewChecker(nil, nil, nil, nil)
	c.openaiBalance = &grantBalanceProbe{}
	previous := openaibilling.Snapshot{
		PlanType: openaibilling.PlanType,
		Balance: openaibilling.Balance{
			Granted: credentials.GrantAmount, Remaining: 25,
			GrantStartAt: credentials.GrantStartAt, ExpiresAt: credentials.GrantExpiresAt,
		},
	}
	raw, _ := json.Marshal(previous)
	account := domain.ProviderAccount{ID: "example", Status: domain.AccountActive, QuotaSnapshot: raw}
	result := c.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: &credentials}, account, true)
	if !result.QuotaSkipped || len(result.QuotaSnapshot) != 0 {
		t.Fatal("lagging Costs must preserve the verified balance and observation time")
	}
}

func TestLaggingCostsStillRespectsScheduledRefreshInterval(t *testing.T) {
	now := time.Unix(1800200000, 0)
	checked := now.Add(-24 * time.Hour)
	credentials := pollingCredentials()
	c := NewChecker(nil, nil, nil, nil)
	c.now = func() time.Time { return now }
	probe := &grantBalanceProbe{}
	c.openaiBalance = probe
	saved := openaibilling.Snapshot{
		PlanType: openaibilling.PlanType,
		Balance: openaibilling.Balance{
			Granted: credentials.GrantAmount, Remaining: 25,
			GrantStartAt: credentials.GrantStartAt, ExpiresAt: credentials.GrantExpiresAt,
		},
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	account := domain.ProviderAccount{ID: "example", Status: domain.AccountActive, QuotaSnapshot: raw, QuotaCheckedAt: &checked}
	credentialsForCheck := openaicompat.Credentials{OpenAIBilling: &credentials}

	for i := 0; i < 6; i++ {
		if result := c.openAIQuota(context.Background(), credentialsForCheck, account, false); !result.QuotaSkipped || len(result.QuotaSnapshot) != 0 {
			t.Fatal("the lagging estimate replaced a saved balance")
		}
		now = now.Add(5 * time.Minute)
	}
	if len(probe.calls) != 1 {
		t.Fatalf("scheduled health checks made %d Costs requests before the billing interval ended", len(probe.calls))
	}
	c.openAIQuota(context.Background(), credentialsForCheck, account, false)
	if len(probe.calls) != 2 {
		t.Fatal("the scheduled refresh did not resume after the billing interval")
	}
	now = now.Add(billingRequestSpacing)
	c.openAIQuota(context.Background(), credentialsForCheck, account, true)
	if len(probe.calls) != 3 {
		t.Fatal("manual refresh did not bypass the ordinary scheduling interval")
	}
}
