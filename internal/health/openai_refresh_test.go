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

type billingScheduleStore struct {
	quotaFailureStore
	slots   map[string]time.Time
	retries map[string]time.Time
}

func (s *billingScheduleStore) ClaimOpenAIBillingPoll(_ context.Context, id string, slot *time.Time, now time.Time) (bool, error) {
	if now.Before(s.retries[id]) || (slot != nil && !s.slots[id].Before(*slot)) {
		return false, nil
	}
	if slot != nil {
		if s.slots == nil {
			s.slots = make(map[string]time.Time)
		}
		s.slots[id] = *slot
	}
	return true, nil
}

func (s *billingScheduleStore) DeferOpenAIBillingPoll(_ context.Context, id string, deadline time.Time) error {
	if s.retries == nil {
		s.retries = make(map[string]time.Time)
	}
	s.retries[id] = deadline
	return nil
}

func billingTestTime(hour, minute int) time.Time {
	return time.Date(2027, 1, 16, hour, minute, 0, 0, beijingTime).UTC()
}

func TestOpenAIBillingRunsOnlyInTwoBeijingWindows(t *testing.T) {
	ctx := context.Background()
	st := &billingScheduleStore{}
	credentials := pollingCredentials()
	account := domain.ProviderAccount{ID: "example"}
	now := billingTestTime(8, 59)
	newChecker := func() *Checker {
		c := NewChecker(st, nil, nil, nil)
		c.now = func() time.Time { return now }
		c.openaiBalance = balanceProbe{err: &openaibilling.RateLimitError{Code: "rate_limit_exceeded"}}
		return c
	}
	check := func(c *Checker) Result {
		return c.openAIQuota(ctx, openaicompat.Credentials{OpenAIBilling: &credentials}, account, false)
	}
	c := newChecker()
	if result := check(c); !result.QuotaSkipped {
		t.Fatal("polled before 09:00 Beijing")
	}
	now = billingTestTime(9, 0)
	if result := check(c); result.QuotaErrorCode != "quota_probe_rate_limited" {
		t.Fatal("09:00 poll did not run")
	}
	c = newChecker()
	for _, clock := range [][2]int{{9, 12}, {9, 30}, {16, 59}, {17, 15}, {21, 0}} {
		now = billingTestTime(clock[0], clock[1])
		if result := check(c); !result.QuotaSkipped {
			t.Fatalf("duplicate or out-of-window poll at %s", now.In(beijingTime))
		}
		if clock[0] == 16 {
			now = billingTestTime(17, 0)
			c.openaiBalance = balanceProbe{}
			if result := check(c); len(result.QuotaSnapshot) == 0 {
				t.Fatal("17:00 poll did not run")
			}
		}
	}
	now = billingTestTime(9, 0).Add(24 * time.Hour)
	if result := check(c); len(result.QuotaSnapshot) == 0 {
		t.Fatal("next day's first poll did not run")
	}
}

func TestBillingRetryAfterSurvivesRestartAndOnlyDefersAffectedAccount(t *testing.T) {
	ctx := context.Background()
	st := &billingScheduleStore{}
	now := billingTestTime(9, 0)
	newChecker := func() *Checker {
		c := NewChecker(st, nil, nil, nil)
		c.now = func() time.Time { return now }
		return c
	}
	first := domain.ProviderAccount{ID: "first"}
	second := domain.ProviderAccount{ID: "second"}
	c := newChecker()
	if !c.claimBillingPoll(ctx, first, false) {
		t.Fatal("missed first poll")
	}
	c.finishBillingPoll(ctx, first.ID, &openaibilling.RateLimitError{RetryAfter: 10 * time.Hour})
	if c.claimBillingPoll(ctx, second, false) {
		t.Fatal("a second account made a burst request")
	}
	now = now.Add(billingRequestSpacing)
	if !c.claimBillingPoll(ctx, second, false) {
		t.Fatal("rate limit blocked the other account")
	}
	c.finishBillingPoll(ctx, second.ID, nil)
	c = newChecker()
	now = billingTestTime(17, 0)
	if c.claimBillingPoll(ctx, first, false) || c.claimBillingPoll(ctx, first, true) {
		t.Fatal("poll bypassed saved Retry-After")
	}
	if !c.claimBillingPoll(ctx, second, false) {
		t.Fatal("eligible account missed afternoon poll")
	}
	c.finishBillingPoll(ctx, second.ID, nil)
	now = billingTestTime(19, 0)
	if c.claimBillingPoll(ctx, first, false) {
		t.Fatal("Retry-After caused an out-of-window poll")
	}
}

func TestConcurrentBillingPollsShareOneRequest(t *testing.T) {
	c := NewChecker(&billingScheduleStore{}, nil, nil, nil)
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
			results <- c.claimBillingPoll(context.Background(), domain.ProviderAccount{ID: id}, true)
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
	now := billingTestTime(9, 0)
	credentials := pollingCredentials()
	raw, _ := json.Marshal(openaicompat.Credentials{BaseURL: "https://api.openai.com/v1", APIKey: "example", OpenAIBilling: &credentials})
	st := &billingScheduleStore{quotaFailureStore: quotaFailureStore{account: domain.ProviderAccount{ID: "example", Provider: domain.ProviderOpenAICompatible, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy}}}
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

type scheduledBillingStore struct{ billingScheduleStore }

func (s *scheduledBillingStore) ClaimProviderHealthChecks(context.Context, int, time.Time, time.Time) ([]domain.ProviderAccount, error) {
	// Match the real claim query: it intentionally returns no quota fields.
	return []domain.ProviderAccount{{ID: s.account.ID, Provider: s.account.Provider, Status: s.account.Status}}, nil
}

func TestScheduledBillingReadsSavedQuotaBeforePolling(t *testing.T) {
	now := billingTestTime(9, 10)
	checked := now.Add(-5 * time.Minute)
	credentials := pollingCredentials()
	raw, _ := json.Marshal(openaicompat.Credentials{BaseURL: "https://api.openai.com/v1", APIKey: "example", OpenAIBilling: &credentials})
	snapshot := json.RawMessage(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5}}`)
	st := &scheduledBillingStore{billingScheduleStore{quotaFailureStore: quotaFailureStore{account: domain.ProviderAccount{ID: "example", Provider: domain.ProviderOpenAICompatible, Status: domain.AccountActive, QuotaCheckedAt: &checked, QuotaSnapshot: snapshot}}}}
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
	now := billingTestTime(12, 0)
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
			c := NewChecker(&billingScheduleStore{}, nil, nil, nil)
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
	c := NewChecker(&billingScheduleStore{}, nil, nil, nil)
	now := billingTestTime(12, 0)
	c.now = func() time.Time { return now }
	c.openaiBalance = &grantBalanceProbe{}
	previous := openaibilling.Snapshot{
		PlanType: openaibilling.PlanType,
		Balance: openaibilling.Balance{
			Granted: credentials.GrantAmount, Remaining: 25,
			GrantStartAt: credentials.GrantStartAt, ExpiresAt: credentials.GrantExpiresAt,
		},
	}
	raw, _ := json.Marshal(previous)
	checkedAt := now.Add(-time.Hour)
	account := domain.ProviderAccount{
		ID: "example", Status: domain.AccountActive, QuotaSnapshot: raw, QuotaCheckedAt: &checkedAt,
		CredentialVersion: 7, LastQuotaErrorCode: "quota_probe_rate_limited",
	}
	result := c.openAIQuota(context.Background(), openaicompat.Credentials{OpenAIBilling: &credentials}, account, true)
	if result.QuotaSkipped || result.costsBehind == nil || result.QuotaErrorCode != "" || len(result.QuotaSnapshot) != 0 {
		t.Fatal("lagging Costs must preserve the verified balance and observation time")
	}
	if result.costsBehind.credentialVersion != account.CredentialVersion || !result.costsBehind.checkedAt.Equal(checkedAt) {
		t.Fatal("the successful read must be recorded against the exact saved balance")
	}
}
