package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
)

func TestPostgresAdminLoginAttemptTracksInvalidCredentials(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	keys := []string{"test-ip:203.0.113.1", "test-credential:admin|203.0.113.1"}
	accepted, err := database.RecordAdminLoginAttempt(ctx, keys, false, time.Now().UTC())
	if err != nil || accepted {
		t.Fatalf("invalid attempt accepted=%v error=%v", accepted, err)
	}
	accepted, err = database.RecordAdminLoginAttempt(ctx, keys, true, time.Now().UTC())
	if err != nil || !accepted {
		t.Fatalf("valid attempt accepted=%v error=%v", accepted, err)
	}
}

func TestPostgresHealthFailureThresholdAndRecovery(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	account := domain.ProviderAccount{
		ID:                   "00000000-0000-4000-8000-000000000701",
		Provider:             domain.ProviderCodex,
		CredentialType:       domain.CredentialSubscription,
		DisplayName:          "Health threshold account",
		SubjectHMAC:          bytes.Repeat([]byte{71}, 32),
		CredentialCiphertext: []byte("encrypted"),
		CredentialVersion:    1,
		Status:               domain.AccountActive,
		HealthStatus:         domain.HealthHealthy,
	}
	if err = database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{ID: "00000000-0000-4000-8000-000000000702", Name: "Health threshold pool", Provider: domain.ProviderCodex}
	if err = database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	checkedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for failure := 1; failure <= 3; failure++ {
		if err = database.RecordProviderHealthFailure(ctx, account.ID, "provider_unavailable", checkedAt, checkedAt.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		stored, getErr := database.GetProviderAccount(ctx, account.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		wantHealth := domain.HealthHealthy
		if failure == 3 {
			wantHealth = domain.HealthUnhealthy
		}
		if stored.ConsecutiveFailures != failure || stored.HealthStatus != wantHealth || stored.LastHealthErrorCode != "provider_unavailable" {
			t.Fatalf("failure %d account = %#v", failure, stored)
		}
	}
	eligible, err := database.ListPoolProviderAccounts(ctx, pool.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(eligible) != 0 {
		t.Fatalf("unhealthy account remained eligible: %#v", eligible)
	}

	if err = database.SetProviderHealth(ctx, account.ID, domain.HealthHealthy, "", checkedAt.Add(5*time.Minute), checkedAt.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	recovered, err := database.GetProviderAccount(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.HealthStatus != domain.HealthHealthy || recovered.ConsecutiveFailures != 0 || recovered.LastHealthErrorCode != "" {
		t.Fatalf("recovered account = %#v", recovered)
	}
	eligible, err = database.ListPoolProviderAccounts(ctx, pool.ID)
	if err != nil || len(eligible) != 1 || eligible[0].ID != account.ID {
		t.Fatalf("eligible accounts after recovery = %#v, %v", eligible, err)
	}
}

func TestPostgresHealthChecksRecoverExpiredCooldowns(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	expired := now.Add(-time.Minute)
	future := now.Add(time.Minute)
	for i, test := range []struct {
		name     string
		status   string
		cooldown *time.Time
		want     bool
	}{
		{name: "expired", status: domain.AccountCoolingDown, cooldown: &expired, want: true},
		{name: "expires now", status: domain.AccountCoolingDown, cooldown: &now, want: true},
		{name: "still cooling", status: domain.AccountCoolingDown, cooldown: &future},
		{name: "disabled", status: domain.AccountDisabled, cooldown: &expired},
		{name: "authentication failed", status: domain.AccountAuthFailed, cooldown: &expired},
	} {
		t.Run(test.name, func(t *testing.T) {
			account := domain.ProviderAccount{
				ID:                   fmt.Sprintf("00000000-0000-4000-8000-%012d", 800+i),
				Provider:             domain.ProviderOpenAICompatible,
				CredentialType:       domain.CredentialAPIKey,
				DisplayName:          "Cooldown recovery test",
				SubjectHMAC:          bytes.Repeat([]byte{byte(80 + i)}, 32),
				CredentialCiphertext: []byte("encrypted"),
				CredentialVersion:    1,
				Status:               domain.AccountActive,
				HealthStatus:         domain.HealthHealthy,
			}
			if err := database.CreateProviderAccount(ctx, account); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := database.DeleteProviderAccount(ctx, account.ID); err != nil {
					t.Error(err)
				}
			}()
			if err := database.UpdateProviderStatus(ctx, account.ID, test.status, test.cooldown); err != nil {
				t.Fatal(err)
			}
			// Cooldown expiry must not wait for the next scheduled health check.
			if err := database.SetProviderHealth(ctx, account.ID, domain.HealthHealthy, "", now, now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			claimedUntil := now.Add(2 * time.Minute)
			accounts, err := database.ClaimProviderHealthChecks(ctx, 1000, now, claimedUntil)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, claimed := range accounts {
				if claimed.ID == account.ID {
					found = true
					if claimed.Status != domain.AccountCoolingDown {
						t.Fatalf("claimed status = %s", claimed.Status)
					}
				}
			}
			if found != test.want {
				t.Fatalf("claimed = %v, want %v", found, test.want)
			}
			reactivated, err := database.ReactivateProviderIfCooldownExpired(ctx, account.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			if reactivated != test.want {
				t.Fatalf("reactivated = %v, want %v", reactivated, test.want)
			}
			stored, err := database.GetProviderAccount(ctx, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			if test.want {
				if stored.Status != domain.AccountActive || stored.CooldownUntil != nil || stored.NextHealthCheckAt == nil || !stored.NextHealthCheckAt.Equal(claimedUntil) {
					t.Fatalf("cooldown did not recover: status=%s cooldown=%v next_check=%v", stored.Status, stored.CooldownUntil, stored.NextHealthCheckAt)
				}
			} else if stored.Status != test.status || stored.CooldownUntil == nil || !stored.CooldownUntil.Equal(*test.cooldown) {
				t.Fatalf("blocked account changed: status=%s cooldown=%v", stored.Status, stored.CooldownUntil)
			}
		})
	}
}

func TestPostgresRequestSuccessPreservesBlockedAccountStatus(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	account := domain.ProviderAccount{
		ID:                   "00000000-0000-4000-8000-000000000703",
		Provider:             domain.ProviderCodex,
		CredentialType:       domain.CredentialSubscription,
		DisplayName:          "Blocked status account",
		SubjectHMAC:          bytes.Repeat([]byte{72}, 32),
		CredentialCiphertext: []byte("encrypted"),
		CredentialVersion:    1,
		Status:               domain.AccountActive,
		HealthStatus:         domain.HealthHealthy,
	}
	if err = database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	checkedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	nextCheckAt := checkedAt.Add(5 * time.Minute)
	if err = database.SetProviderHealth(ctx, account.ID, domain.HealthHealthy, "", checkedAt, nextCheckAt); err != nil {
		t.Fatal(err)
	}
	quotaSnapshot := []byte(`{"weekly":{"remaining_percent":75}}`)
	if err = database.UpdateProviderDetails(ctx, account.ID, "", quotaSnapshot, checkedAt); err != nil {
		t.Fatal(err)
	}
	probeFailedAt := checkedAt.Add(time.Minute)
	nextCheckAt = probeFailedAt.Add(5 * time.Minute)
	if err = database.SetProviderQuotaError(ctx, account.ID, "quota_probe_rate_limited", nextCheckAt); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordRequestSuccess(ctx, account.ID, "00000000-0000-4000-8000-000000000704", probeFailedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, err := database.GetProviderAccount(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.HealthStatus != domain.HealthHealthy || stored.LastHealthErrorCode != "" || stored.LastQuotaErrorCode != "quota_probe_rate_limited" {
		t.Fatalf("account freshness after request success = %#v", stored)
	}
	var storedQuota struct {
		Weekly struct {
			RemainingPercent float64 `json:"remaining_percent"`
		} `json:"weekly"`
	}
	if decodeErr := json.Unmarshal(stored.QuotaSnapshot, &storedQuota); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if stored.QuotaCheckedAt == nil || !stored.QuotaCheckedAt.Equal(checkedAt) || storedQuota.Weekly.RemainingPercent != 75 {
		t.Fatalf("cached quota changed after request success = %#v", stored)
	}
	refreshedAt := probeFailedAt.Add(2 * time.Minute)
	if err = database.UpdateProviderDetails(ctx, account.ID, "", []byte(`{"weekly":{"remaining_percent":70}}`), refreshedAt); err != nil {
		t.Fatal(err)
	}
	stored, err = database.GetProviderAccount(ctx, account.ID)
	if err != nil || stored.LastQuotaErrorCode != "" || stored.QuotaCheckedAt == nil || !stored.QuotaCheckedAt.Equal(refreshedAt) {
		t.Fatalf("quota freshness after successful refresh = %#v, %v", stored, err)
	}
	if err = database.SetProviderUsageAllowed(ctx, account.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordRequestSuccess(ctx, account.ID, "00000000-0000-4000-8000-000000000704", probeFailedAt.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, err = database.GetProviderAccount(ctx, account.ID)
	if err != nil || stored.Status != domain.AccountExhausted {
		t.Fatalf("account after request success = %#v, %v", stored, err)
	}
	if stored.NextHealthCheckAt == nil || !stored.NextHealthCheckAt.Equal(nextCheckAt) {
		t.Fatalf("quota check was postponed after request success: %#v", stored)
	}
	if err = database.SetProviderUsageAllowed(ctx, account.ID, true); err != nil {
		t.Fatal(err)
	}
	stored, err = database.GetProviderAccount(ctx, account.ID)
	if err != nil || stored.Status != domain.AccountActive {
		t.Fatalf("account after usage recovery = %#v, %v", stored, err)
	}
	if err = database.UpdateProviderStatus(ctx, account.ID, domain.AccountDisabled, nil); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordRequestSuccess(ctx, account.ID, "00000000-0000-4000-8000-000000000704", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	stored, err = database.GetProviderAccount(ctx, account.ID)
	if err != nil || stored.Status != domain.AccountDisabled {
		t.Fatalf("disabled account after request success = %#v, %v", stored, err)
	}
}

func TestPostgresAssignmentAndUsage(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatal(err)
	}
	account := domain.ProviderAccount{ID: "00000000-0000-4000-8000-000000000001", Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription, DisplayName: "Test account", SubjectHMAC: bytes.Repeat([]byte{8}, 32), CredentialCiphertext: []byte("encrypted"), CredentialVersion: 1, Status: domain.AccountActive}
	if err = database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	quotaCheckedAt := time.Now().UTC().Truncate(time.Microsecond)
	quotaSnapshot := []byte(`{"credits":{"remaining":499}}`)
	if err = database.UpdateProviderDetails(ctx, account.ID, "", quotaSnapshot, quotaCheckedAt); err != nil {
		t.Fatal(err)
	}
	duplicate := account
	duplicate.ID = "00000000-0000-4000-8000-000000000099"
	if err = database.CreateProviderAccount(ctx, duplicate); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate subject error = %v", err)
	}
	pool := domain.Pool{ID: "00000000-0000-4000-8000-000000000002", Name: "Test pool", Provider: domain.ProviderCodex}
	if err = database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	keys := []domain.APIKey{
		{ID: "00000000-0000-4000-8000-000000000011", PoolID: pool.ID, EmployeeName: "Employee A", KeyHMAC: bytes.Repeat([]byte{1}, 32), KeyHint: "0001"},
		{ID: "00000000-0000-4000-8000-000000000012", PoolID: pool.ID, EmployeeName: "Employee B", KeyHMAC: bytes.Repeat([]byte{2}, 32), KeyHint: "0002"},
		{ID: "00000000-0000-4000-8000-000000000013", PoolID: pool.ID, EmployeeName: "Employee C", KeyHMAC: bytes.Repeat([]byte{3}, 32), KeyHint: "0003"},
		{ID: "00000000-0000-4000-8000-000000000014", PoolID: pool.ID, EmployeeName: "Employee D", KeyHMAC: bytes.Repeat([]byte{4}, 32), KeyHint: "0004"},
	}
	for i := 0; i < 3; i++ {
		assigned, createErr := database.CreateAPIKeyAndBind(ctx, keys[i])
		if createErr != nil || assigned != account.ID {
			t.Fatalf("key %d assignment = %q, %v", i, assigned, createErr)
		}
	}
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatalf("capacity setting update error = %v", err)
	}
	if _, err = database.CreateAPIKeyAndBind(ctx, keys[3]); !errors.Is(err, ErrNoEligibleAccount) {
		t.Fatalf("fourth assignment error = %v, want no eligible account", err)
	}
	if err = database.RevokeAPIKey(ctx, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = database.CreateAPIKeyAndBind(ctx, keys[3]); err != nil {
		t.Fatalf("assignment after revoke error = %v", err)
	}
	route, err := database.ResolveAPIKey(ctx, keys[2].KeyHMAC)
	if err != nil || route.Account.ID != account.ID || route.Pool.ID != pool.ID || !route.MembershipEnabled {
		t.Fatalf("route = %#v, %v", route, err)
	}
	assertRoutedQuota(t, route.Account, quotaCheckedAt)
	pinned, err := database.ResolvePinnedAPIKey(ctx, keys[2].KeyHMAC, pool.ID, account.ID)
	if err != nil {
		t.Fatalf("pinned route = %#v, %v", pinned, err)
	}
	assertRoutedQuota(t, pinned.Account, quotaCheckedAt)
	sessionHash := bytes.Repeat([]byte{9}, 32)
	if err = database.SaveSessionBinding(ctx, keys[2].ID, pool.ID, sessionHash, account.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sessionAccount, resolveErr := database.ResolveSessionAccount(ctx, keys[2].ID, sessionHash)
	if resolveErr != nil || sessionAccount.ID != account.ID {
		t.Fatalf("session account = %#v, %v", sessionAccount, resolveErr)
	}
	assertRoutedQuota(t, sessionAccount, quotaCheckedAt)
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if route, err = database.ResolveAPIKey(ctx, keys[2].KeyHMAC); err != nil || route.MembershipEnabled {
		t.Fatalf("disabled route = %#v, %v", route, err)
	}
	if _, resolveErr := database.ResolveSessionAccount(ctx, keys[2].ID, sessionHash); !errors.Is(resolveErr, ErrNotFound) {
		t.Fatalf("disabled membership continuation error = %v", resolveErr)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	assertUsageActivity(t, ctx, database, account, keys[2])
}

func assertRoutedQuota(t *testing.T, account domain.ProviderAccount, checkedAt time.Time) {
	t.Helper()
	var quota struct {
		Credits struct {
			Remaining float64 `json:"remaining"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(account.QuotaSnapshot, &quota); err != nil || account.QuotaCheckedAt == nil ||
		!account.QuotaCheckedAt.Equal(checkedAt) || quota.Credits.Remaining != 499 {
		t.Fatalf("routed quota = snapshot %s, checked at %v, error %v", account.QuotaSnapshot, account.QuotaCheckedAt, err)
	}
}

func assertUsageActivity(t *testing.T, ctx context.Context, database *Postgres, account domain.ProviderAccount, key domain.APIKey) {
	t.Helper()
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	firstUsageEvent := bytes.Repeat([]byte{10}, 32)
	if err := database.AddUsage(ctx, key.ID, firstUsageEvent, "test-model", day, 10, 4); err != nil {
		t.Fatal(err)
	}
	if err := database.AddUsage(ctx, key.ID, firstUsageEvent, "test-model", day, 10, 4); err != nil {
		t.Fatal(err)
	}
	if err := database.AddUsage(ctx, key.ID, bytes.Repeat([]byte{11}, 32), "test-model", day, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := database.AddUsage(ctx, key.ID, bytes.Repeat([]byte{12}, 32), "second-model", day, 30, 2); err != nil {
		t.Fatal(err)
	}
	employees, err := database.ListUsageEmployees(ctx, domain.UsageSummaryFilter{APIKeyID: key.ID, Limit: 1})
	if err != nil || len(employees) != 1 || employees[0].EmployeeName != key.EmployeeName || employees[0].KeyCount != 1 || employees[0].ModelCount != 2 || employees[0].InputTokens != 42 || employees[0].OutputTokens != 7 {
		t.Fatalf("employee usage = %#v, %v", employees, err)
	}
	details, err := database.ListUsageDetails(ctx, employees[0].EmployeeID, domain.UsageSummaryFilter{Limit: 10})
	if err != nil || len(details) != 2 || details[0].Model != "second-model" || details[0].InputTokens != 30 || details[1].Model != "test-model" || details[1].InputTokens != 12 {
		t.Fatalf("employee usage details = %#v, %v", details, err)
	}
	totals, err := database.GetUsageTotals(ctx, domain.UsageSummaryFilter{APIKeyID: key.ID})
	if err != nil || totals.InputTokens != 42 || totals.OutputTokens != 7 {
		t.Fatalf("usage totals = %#v, %v", totals, err)
	}
	topKeys, err := database.ListTopUsageKeys(ctx, domain.UsageSummaryFilter{}, 1)
	if err != nil || len(topKeys) != 1 || topKeys[0].APIKeyID != key.ID || topKeys[0].InputTokens != 42 || topKeys[0].OutputTokens != 7 {
		t.Fatalf("top usage keys = %#v, %v", topKeys, err)
	}
	listedKeys, err := database.ListAPIKeys(ctx)
	if err != nil || len(listedKeys) == 0 || listedKeys[0].ID != key.ID || listedKeys[0].LastUsedAt == nil || !listedKeys[0].LastUsedAt.Equal(day) {
		t.Fatalf("API keys with activity = %#v, %v", listedKeys, err)
	}
	assertDefaultModelResolution(t, database, key)
	requestAt := day.Add(time.Hour)
	if err = database.RecordRequestSuccess(ctx, account.ID, key.ID, requestAt); err != nil {
		t.Fatal(err)
	}
	listedKeys, err = database.ListAPIKeys(ctx)
	if err != nil || listedKeys[0].LastUsedAt == nil || !listedKeys[0].LastUsedAt.Equal(requestAt) {
		t.Fatalf("API key last used = %#v, %v", listedKeys, err)
	}
}

func TestPostgresConcurrentAssignmentHonorsCapacity(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatal(err)
	}
	account := domain.ProviderAccount{ID: "00000000-0000-4000-8000-000000000101", Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription, DisplayName: "Concurrent account", SubjectHMAC: bytes.Repeat([]byte{7}, 32), CredentialCiphertext: []byte("encrypted"), CredentialVersion: 1, Status: domain.AccountActive}
	if err = database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{ID: "00000000-0000-4000-8000-000000000102", Name: "Concurrent pool", Provider: domain.ProviderCodex}
	if err = database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		i := i
		wait.Add(1)
		go func() {
			defer wait.Done()
			key := domain.APIKey{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", 200+i), PoolID: pool.ID, EmployeeName: fmt.Sprintf("Concurrent %d", i), KeyHMAC: bytes.Repeat([]byte{byte(20 + i)}, 32), KeyHint: fmt.Sprintf("%04d", i)}
			_, createErr := database.CreateAPIKeyAndBind(ctx, key)
			results <- createErr
		}()
	}
	wait.Wait()
	close(results)
	successes, noEligibleErrors := 0, 0
	for result := range results {
		if result == nil {
			successes++
		} else if errors.Is(result, ErrNoEligibleAccount) {
			noEligibleErrors++
		} else {
			t.Fatalf("unexpected assignment error: %v", result)
		}
	}
	if successes != 3 || noEligibleErrors != 1 {
		t.Fatalf("successes=%d no_eligible_errors=%d", successes, noEligibleErrors)
	}
}

func TestPostgresAssignmentsAndDeletionDoNotUseGlobalLock(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatal(err)
	}

	accounts := []domain.ProviderAccount{
		{ID: "00000000-0000-4000-8000-000000000901", DisplayName: "Pool A account", SubjectHMAC: bytes.Repeat([]byte{91}, 32)},
		{ID: "00000000-0000-4000-8000-000000000902", DisplayName: "Pool B account", SubjectHMAC: bytes.Repeat([]byte{92}, 32)},
		{ID: "00000000-0000-4000-8000-000000000903", DisplayName: "Deletion account", SubjectHMAC: bytes.Repeat([]byte{93}, 32)},
	}
	for index := range accounts {
		accounts[index].Provider = domain.ProviderCodex
		accounts[index].CredentialType = domain.CredentialSubscription
		accounts[index].CredentialCiphertext = []byte("encrypted")
		accounts[index].CredentialVersion = 1
		accounts[index].Status = domain.AccountActive
		if err = database.CreateProviderAccount(ctx, accounts[index]); err != nil {
			t.Fatal(err)
		}
	}
	pools := []domain.Pool{
		{ID: "00000000-0000-4000-8000-000000000911", Name: "Independent pool A", Provider: domain.ProviderCodex},
		{ID: "00000000-0000-4000-8000-000000000912", Name: "Independent pool B", Provider: domain.ProviderCodex},
	}
	for index, pool := range pools {
		if err = database.CreatePool(ctx, pool); err != nil {
			t.Fatal(err)
		}
		if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: accounts[index].ID, Weight: 1, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	blocker, err := database.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	if _, err = blocker.Exec(ctx, `SELECT pg_advisory_xact_lock(731242002)`); err != nil {
		t.Fatal(err)
	}
	if err = database.queries.WithTx(blocker).LockPoolAssignments(ctx, pools[0].ID); err != nil {
		t.Fatal(err)
	}

	poolBResult := make(chan error, 1)
	go func() {
		_, createErr := database.CreateAPIKeyAndBind(ctx, domain.APIKey{
			ID: "00000000-0000-4000-8000-000000000921", PoolID: pools[1].ID,
			EmployeeName: "Pool B employee", KeyHMAC: bytes.Repeat([]byte{94}, 32), KeyHint: "0094",
		})
		poolBResult <- createErr
	}()
	select {
	case createErr := <-poolBResult:
		if createErr != nil {
			t.Fatal(createErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("assignment in another pool waited for an unrelated lock")
	}

	deleteResult := make(chan error, 1)
	go func() { deleteResult <- database.DeleteProviderAccount(ctx, accounts[2].ID) }()
	select {
	case deleteErr := <-deleteResult:
		if deleteErr != nil {
			t.Fatal(deleteErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider deletion waited for the legacy global lock")
	}

	poolAResult := make(chan error, 1)
	go func() {
		_, createErr := database.CreateAPIKeyAndBind(ctx, domain.APIKey{
			ID: "00000000-0000-4000-8000-000000000922", PoolID: pools[0].ID,
			EmployeeName: "Pool A employee", KeyHMAC: bytes.Repeat([]byte{95}, 32), KeyHint: "0095",
		})
		poolAResult <- createErr
	}()
	select {
	case createErr := <-poolAResult:
		t.Fatalf("assignment in the locked pool completed early: %v", createErr)
	case <-time.After(150 * time.Millisecond):
	}
	if err = blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case createErr := <-poolAResult:
		if createErr != nil {
			t.Fatal(createErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("assignment did not resume after its pool lock was released")
	}
}

func TestPostgresCrossPoolAssignmentHonorsSharedAccountCapacity(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 1}); err != nil {
		t.Fatal(err)
	}
	account := domain.ProviderAccount{
		ID: "00000000-0000-4000-8000-000000000931", Provider: domain.ProviderCodex,
		CredentialType: domain.CredentialSubscription, DisplayName: "Shared account",
		SubjectHMAC: bytes.Repeat([]byte{96}, 32), CredentialCiphertext: []byte("encrypted"),
		CredentialVersion: 1, Status: domain.AccountActive,
	}
	if err = database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	pools := []domain.Pool{
		{ID: "00000000-0000-4000-8000-000000000932", Name: "Shared capacity pool A", Provider: domain.ProviderCodex},
		{ID: "00000000-0000-4000-8000-000000000933", Name: "Shared capacity pool B", Provider: domain.ProviderCodex},
	}
	for _, pool := range pools {
		if err = database.CreatePool(ctx, pool); err != nil {
			t.Fatal(err)
		}
		if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: account.ID, Weight: 1, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	blocker, err := database.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	if _, err = database.queries.WithTx(blocker).LockProviderAccountForDeletion(ctx, account.ID); err != nil {
		t.Fatal(err)
	}

	results := make(chan error, len(pools))
	for index, pool := range pools {
		index, pool := index, pool
		go func() {
			_, createErr := database.CreateAPIKeyAndBind(ctx, domain.APIKey{
				ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", 940+index), PoolID: pool.ID,
				EmployeeName: fmt.Sprintf("Shared employee %d", index),
				KeyHMAC:      bytes.Repeat([]byte{byte(97 + index)}, 32), KeyHint: fmt.Sprintf("009%d", 7+index),
			})
			results <- createErr
		}()
	}
	time.Sleep(150 * time.Millisecond)
	if err = blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	successes, noEligibleErrors := 0, 0
	for range pools {
		select {
		case createErr := <-results:
			if createErr == nil {
				successes++
			} else if errors.Is(createErr, ErrNoEligibleAccount) {
				noEligibleErrors++
			} else {
				t.Fatalf("unexpected assignment error: %v", createErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cross-pool assignment did not finish")
		}
	}
	if successes != 1 || noEligibleErrors != 1 {
		t.Fatalf("successes=%d no_eligible_errors=%d", successes, noEligibleErrors)
	}
}

func TestPostgresMixedPoolPrefersSubscriptionPriority(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatal(err)
	}
	first := domain.ProviderAccount{ID: "00000000-0000-4000-8000-000000000301", Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription, DisplayName: "First", SubjectHMAC: bytes.Repeat([]byte{31}, 32), CredentialCiphertext: []byte("encrypted"), CredentialVersion: 1, Status: domain.AccountActive}
	second := first
	second.ID = "00000000-0000-4000-8000-000000000302"
	second.DisplayName = "Second"
	second.Provider = domain.ProviderOpenAICompatible
	second.CredentialType = domain.CredentialAPIKey
	second.SubjectHMAC = bytes.Repeat([]byte{32}, 32)
	if err = database.CreateProviderAccount(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err = database.CreateProviderAccount(ctx, second); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{ID: "00000000-0000-4000-8000-000000000303", Name: "Least assigned pool", Provider: domain.ProviderCodex}
	if err = database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: first.ID, Weight: 1, Priority: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	seed := domain.APIKey{ID: "00000000-0000-4000-8000-000000000304", PoolID: pool.ID, EmployeeName: "Seed", KeyHMAC: bytes.Repeat([]byte{33}, 32), KeyHint: "seed"}
	if assigned, createErr := database.CreateAPIKeyAndBind(ctx, seed); createErr != nil || assigned != first.ID {
		t.Fatalf("seed assignment=%s error=%v", assigned, createErr)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: second.ID, Weight: 1, Priority: 100, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	pools, listErr := database.ListPools(ctx)
	var storedPool domain.Pool
	for _, candidate := range pools {
		if candidate.ID == pool.ID {
			storedPool = candidate
			break
		}
	}
	if listErr != nil || storedPool.Provider != domain.ProviderMixed {
		t.Fatalf("mixed pool=%#v error=%v", pools, listErr)
	}
	next := domain.APIKey{ID: "00000000-0000-4000-8000-000000000305", PoolID: pool.ID, EmployeeName: "Next", KeyHMAC: bytes.Repeat([]byte{34}, 32), KeyHint: "next"}
	if assigned, createErr := database.CreateAPIKeyAndBind(ctx, next); createErr != nil || assigned != first.ID {
		t.Fatalf("priority account=%s error=%v", assigned, createErr)
	}
}

func TestPostgresAPIKeyCapacityRoutesToAvailableAccount(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.UpdateSettings(ctx, domain.Settings{MaxAPIKeysPerAccount: 3}); err != nil {
		t.Fatal(err)
	}
	primary := domain.ProviderAccount{ID: "00000000-0000-4000-8000-000000000401", Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription, DisplayName: "Primary account", SubjectHMAC: bytes.Repeat([]byte{41}, 32), CredentialCiphertext: []byte("encrypted"), CredentialVersion: 1, Status: domain.AccountActive}
	secondary := primary
	secondary.ID = "00000000-0000-4000-8000-000000000405"
	secondary.DisplayName = "Secondary account"
	secondary.SubjectHMAC = bytes.Repeat([]byte{45}, 32)
	if err = database.CreateProviderAccount(ctx, primary); err != nil {
		t.Fatal(err)
	}
	if err = database.CreateProviderAccount(ctx, secondary); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{ID: "00000000-0000-4000-8000-000000000402", Name: "Capacity pool", Provider: domain.ProviderCodex}
	if err = database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: primary.ID, Weight: 1, Priority: 0, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = database.AddPoolAccount(ctx, domain.PoolAccount{PoolID: pool.ID, ProviderAccountID: secondary.ID, Weight: 1, Priority: 100, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 4; index++ {
		key := domain.APIKey{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", 410+index), PoolID: pool.ID, EmployeeName: fmt.Sprintf("Employee %d", index+1), KeyHMAC: bytes.Repeat([]byte{byte(50 + index)}, 32), KeyHint: fmt.Sprintf("key%d", index+1)}
		assigned, createErr := database.CreateAPIKeyAndBind(ctx, key)
		want := primary.ID
		if index == 3 {
			want = secondary.ID
		}
		if createErr != nil || assigned != want {
			t.Fatalf("key %d assignment=%s want=%s error=%v", index+1, assigned, want, createErr)
		}
	}
}

func TestPostgresPoolChatCreditsToggleIsVisibleToExistingKey(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	accountID := "00000000-0000-4000-8000-000000009241"
	poolID := "00000000-0000-4000-8000-000000009242"
	keyID := "00000000-0000-4000-8000-000000009243"
	digest := bytes.Repeat([]byte{184}, 32)
	account := domain.ProviderAccount{ID: accountID, Provider: domain.ProviderOpenAICompatible, CredentialType: domain.CredentialAPIKey,
		DisplayName: "Example business account", SubjectHMAC: digest, CredentialCiphertext: []byte("encrypted"), Status: domain.AccountActive}
	if err := database.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{ID: poolID, Name: "Example business pool", Provider: domain.ProviderOpenAICompatible,
		Accounts: []domain.PoolAccount{{ProviderAccountID: accountID, Weight: 1, Enabled: true}},
	}
	if err := database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateAPIKeyAndBind(ctx, domain.APIKey{ID: keyID, PoolID: poolID, KeyHMAC: digest, EmployeeName: "Example"}); err != nil {
		t.Fatal(err)
	}
	policy := domain.ChatCreditRoute{Enabled: true, AccountIDs: []string{"example"}, Models: map[string]string{"qwen-example": "gpt-example"}}
	if err := database.ConfigurePoolChatCredits(ctx, poolID, policy); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false, true} {
		if err := database.SetPoolChatCreditsEnabled(ctx, poolID, enabled); err != nil {
			t.Fatal(err)
		}
		route, err := database.ResolveAPIKey(ctx, digest)
		if err != nil {
			t.Fatal(err)
		}
		if route.Account.ID != accountID || route.Pool.ChatCredits == nil || route.Pool.ChatCredits.Enabled != enabled ||
			route.Pool.ChatCredits.Models["qwen-example"] != "gpt-example" || len(route.Pool.ChatCredits.AccountIDs) != 1 {
			t.Fatalf("unexpected policy or key binding: %+v", route.Pool.ChatCredits)
		}
	}
}

func TestPostgresListPoolQuotaAccountsIncludesCoolingDownAndExcludesDisabled(t *testing.T) {
	databaseURL := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	database, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	checkedAt := time.Now().UTC().Truncate(time.Microsecond)
	cooldownUntil := checkedAt.Add(15 * time.Minute)
	activeID := "00000000-0000-4000-8000-000000009301"
	coolingID := "00000000-0000-4000-8000-000000009302"
	disabledID := "00000000-0000-4000-8000-000000009303"
	membershipDisabledID := "00000000-0000-4000-8000-000000009304"
	poolID := "00000000-0000-4000-8000-000000009305"

	for _, acc := range []domain.ProviderAccount{
		{
			ID: activeID, Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription,
			DisplayName: "Secret Active", Email: "active@example.test", SubjectHMAC: bytes.Repeat([]byte{201}, 32),
			CredentialCiphertext: []byte("secret-1"), Status: domain.AccountActive, HealthStatus: domain.HealthHealthy,
			QuotaSnapshot: json.RawMessage(`{"plan_type":"pro","usage_allowed":true}`), QuotaCheckedAt: &checkedAt,
		},
		{
			ID: coolingID, Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription,
			DisplayName: "Secret Cooling", Email: "cooling@example.test", SubjectHMAC: bytes.Repeat([]byte{202}, 32),
			CredentialCiphertext: []byte("secret-2"), Status: domain.AccountCoolingDown, HealthStatus: domain.HealthHealthy,
			QuotaSnapshot: json.RawMessage(`{"plan_type":"plus","usage_allowed":false}`), QuotaCheckedAt: &checkedAt,
			LastQuotaErrorCode: "quota_probe_rate_limited",
		},
		{
			ID: disabledID, Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription,
			DisplayName: "Disabled", SubjectHMAC: bytes.Repeat([]byte{203}, 32),
			CredentialCiphertext: []byte("secret-3"), Status: domain.AccountDisabled,
		},
		{
			ID: membershipDisabledID, Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription,
			DisplayName: "Membership Disabled", SubjectHMAC: bytes.Repeat([]byte{204}, 32),
			CredentialCiphertext: []byte("secret-4"), Status: domain.AccountActive,
		},
	} {
		if err := database.CreateProviderAccount(ctx, acc); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.UpdateProviderStatus(ctx, coolingID, domain.AccountCoolingDown, &cooldownUntil); err != nil {
		t.Fatal(err)
	}
	pool := domain.Pool{
		ID: poolID, Name: "Quota Accounts Test Pool", Provider: domain.ProviderCodex,
		Accounts: []domain.PoolAccount{
			{ProviderAccountID: activeID, Weight: 1, Priority: 0, Enabled: true},
			{ProviderAccountID: coolingID, Weight: 1, Priority: 1, Enabled: true},
			{ProviderAccountID: disabledID, Weight: 1, Priority: 2, Enabled: true},
			{ProviderAccountID: membershipDisabledID, Weight: 1, Priority: 3, Enabled: false},
		},
	}
	if err := database.CreatePool(ctx, pool); err != nil {
		t.Fatal(err)
	}

	got, err := database.ListPoolQuotaAccounts(ctx, poolID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != activeID || got[1].ID != coolingID {
		t.Fatalf("ListPoolQuotaAccounts = %#v", got)
	}
	for _, account := range got {
		if account.Email != "" || len(account.CredentialCiphertext) != 0 {
			t.Fatalf("ListPoolQuotaAccounts leaked sensitive account metadata: %#v", account)
		}
		if account.DisplayName == "" {
			t.Fatalf("missing display name on %#v", account)
		}
		if account.QuotaCheckedAt == nil || len(account.QuotaSnapshot) == 0 {
			t.Fatalf("missing quota metadata on %#v", account)
		}
	}
	if got[1].LastQuotaErrorCode != "quota_probe_rate_limited" || got[1].CooldownUntil == nil {
		t.Fatalf("cooling account metadata = %#v", got[1])
	}
}
