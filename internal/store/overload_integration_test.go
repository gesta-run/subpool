package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/id"
	"github.com/gesta-run/subpool/internal/store/storedb"
)

func overloadTestAccount(t *testing.T) (*Postgres, string) {
	t.Helper()
	url := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	db, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	accountID, err := id.New()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(accountID))
	if err = db.CreateProviderAccount(context.Background(), domain.ProviderAccount{
		ID: accountID, Provider: domain.ProviderCodex, CredentialType: domain.CredentialSubscription,
		DisplayName: "Illustrative overload account", SubjectHMAC: digest[:], CredentialCiphertext: []byte("encrypted"),
		CredentialVersion: 1, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DeleteProviderAccount(context.Background(), accountID); err != nil {
			t.Error(err)
		}
	})
	return db, accountID
}

func TestProviderOverloadCooldownAndRecovery(t *testing.T) {
	db, account := overloadTestAccount(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i := 0; i < 5; i++ {
		until, err := db.RecordProviderOverload(ctx, account, now.Add(time.Duration(i)*10*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if (until != nil) != (i == 4) {
			t.Fatalf("attempt %d cooldown = %v", i+1, until)
		}
	}
	want := now.Add(40*time.Second + 30*time.Minute)
	// A successful quota probe and a shorter, concurrent rate limit must not
	// erase the overload cooldown or permanently disable the account.
	if err := db.SetProviderHealth(ctx, account, domain.HealthHealthy, "", now.Add(time.Minute), now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetProviderUsageAllowed(ctx, account, true); err != nil {
		t.Fatal(err)
	}
	if updated, err := db.UpdateProviderCredentialCAS(ctx, account, 1, []byte("illustrative refreshed credential"), 2); err != nil || !updated {
		t.Fatalf("credential refresh = %v, %v", updated, err)
	}
	if err := db.RecordRequestSuccess(ctx, account, account, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	shorter := now.Add(2 * time.Minute)
	if err := db.UpdateProviderStatus(ctx, account, domain.AccountCoolingDown, &shorter); err != nil {
		t.Fatal(err)
	}
	if until, err := db.RecordProviderOverload(ctx, account, now.Add(time.Minute)); err != nil || until != nil {
		t.Fatalf("inflight overload reopened cooldown: %v, %v", until, err)
	}
	a, err := db.GetProviderAccount(ctx, account)
	if err != nil || a.Status != domain.AccountCoolingDown || a.CooldownUntil == nil || !a.CooldownUntil.Equal(want) {
		t.Fatalf("cooldown account = %#v, %v", a, err)
	}
	if recovered, err := db.ReactivateProviderIfCooldownExpired(ctx, account, want.Add(-time.Microsecond)); err != nil || recovered {
		t.Fatalf("recovered early = %v, %v", recovered, err)
	}
	if recovered, err := db.ReactivateProviderIfCooldownExpired(ctx, account, want); err != nil || !recovered {
		t.Fatalf("recovered at expiry = %v, %v", recovered, err)
	}
	if until, err := db.RecordProviderOverload(ctx, account, want); err != nil || until != nil {
		t.Fatalf("old failures leaked into recovery: %v, %v", until, err)
	}
}

func TestProviderOverloadUsesRollingWindowAcrossInstances(t *testing.T) {
	db, account := overloadTestAccount(t)
	other, err := Open(context.Background(), os.Getenv("SUBPOOL_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i, offset := range []time.Duration{0, 10 * time.Second, 20 * time.Second, 30 * time.Second, time.Minute, time.Minute + time.Second} {
		recorder := db
		if i >= 4 {
			recorder = other
		}
		until, err := recorder.RecordProviderOverload(context.Background(), account, now.Add(offset))
		if err != nil || (until != nil) != (i == 5) {
			t.Fatalf("attempt %d cooldown = %v, %v", i+1, until, err)
		}
	}
}

func TestProviderOverloadSerializesConcurrentInstances(t *testing.T) {
	db, account := overloadTestAccount(t)
	other, err := Open(context.Background(), os.Getenv("SUBPOOL_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	var opened atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < 10; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			recorder := db
			if i%2 == 1 {
				recorder = other
			}
			until, err := recorder.RecordProviderOverload(context.Background(), account, now.Add(time.Duration(i)*time.Microsecond))
			if err != nil {
				t.Error(err)
			} else if until != nil {
				opened.Add(1)
			}
		}(i)
	}
	workers.Wait()
	if opened.Load() != 1 {
		t.Fatalf("cooldown opened %d times", opened.Load())
	}
}

func TestProviderOverloadPreservesUnavailableAccounts(t *testing.T) {
	for _, status := range []string{domain.AccountDisabled, domain.AccountAuthFailed, domain.AccountExhausted, domain.AccountCoolingDown} {
		t.Run(status, func(t *testing.T) {
			db, account := overloadTestAccount(t)
			ctx := context.Background()
			now := time.Now().UTC().Truncate(time.Microsecond)
			longer := now.Add(time.Hour)
			if err := db.UpdateProviderStatus(ctx, account, status, &longer); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 5; i++ {
				if until, err := db.RecordProviderOverload(ctx, account, now); err != nil || until != nil {
					t.Fatalf("unavailable account changed: %v, %v", until, err)
				}
			}
			a, err := db.GetProviderAccount(ctx, account)
			if err != nil || a.Status != status || a.CooldownUntil == nil || !a.CooldownUntil.Equal(longer) {
				t.Fatalf("unavailable account = %#v, %v", a, err)
			}
		})
	}
}

func TestProviderOverloadDeadlineSurvivesStatusRecovery(t *testing.T) {
	for _, recovery := range []string{"quota", "credential refresh", "request success"} {
		t.Run(recovery, func(t *testing.T) {
			db, account := overloadTestAccount(t)
			ctx := context.Background()
			digest := sha256.Sum256([]byte(account))
			key := domain.APIKey{ID: account, PoolID: account, EmployeeName: "Illustrative overload employee", KeyHMAC: digest[:], KeyHint: "test"}
			if err := db.CreatePool(ctx, domain.Pool{ID: account, Name: "Illustrative overload pool " + account, Provider: domain.ProviderCodex,
				Accounts: []domain.PoolAccount{{ProviderAccountID: account, Weight: 1, Enabled: true}}}); err != nil {
				t.Fatal(err)
			}
			if _, err := db.CreateAPIKeyAndBind(ctx, key); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				// The store has no key or pool deletion API; remove only these fixtures.
				if _, err := db.pool.Exec(ctx, `WITH removed AS (
					DELETE FROM api_keys WHERE id = $1 RETURNING employee_id
				) DELETE FROM employees WHERE id IN (SELECT employee_id FROM removed)`, key.ID); err != nil {
					t.Error(err)
				}
				if _, err := db.pool.Exec(ctx, "DELETE FROM pools WHERE id = $1", key.PoolID); err != nil {
					t.Error(err)
				}
			})
			if err := db.SaveSessionBinding(ctx, key.ID, key.PoolID, digest[:], account, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Microsecond)
			for i := 0; i < providerOverloadThreshold; i++ {
				if _, err := db.RecordProviderOverload(ctx, account, now); err != nil {
					t.Fatal(err)
				}
			}
			if recovery == "quota" {
				if err := db.SetProviderUsageAllowed(ctx, account, false); err != nil {
					t.Fatal(err)
				}
				if err := db.SetProviderUsageAllowed(ctx, account, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := db.UpdateProviderStatus(ctx, account, domain.AccountAuthFailed, nil); err != nil {
					t.Fatal(err)
				}
				if recovery == "credential refresh" {
					if updated, err := db.UpdateProviderCredentialCAS(ctx, account, 1, []byte("illustrative credential"), 2); err != nil || !updated {
						t.Fatalf("refresh=%v err=%v", updated, err)
					}
				} else if err := db.RecordRequestSuccess(ctx, account, key.ID, now); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.SetProviderHealth(ctx, account, domain.HealthHealthy, "", now, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			want := now.Add(providerOverloadCooldown)
			assertOverloadRoutingBlocked(t, db, key, digest[:], want)
			// Expire both deadlines without waiting or changing the database clock.
			if err := db.queries.SetProviderOverloadCooldown(ctx, storedb.SetProviderOverloadCooldownParams{
				ProviderAccountID: account, CooldownUntil: dbTime(now.Add(-time.Second)),
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateProviderStatus(ctx, account, domain.AccountActive, nil); err != nil {
				t.Fatal(err)
			}
			if got, err := db.ListPoolProviderAccounts(ctx, key.PoolID); err != nil || len(got) != 1 {
				t.Fatalf("eligible accounts after expiry=%v err=%v", got, err)
			}
		})
	}
}

func assertOverloadRoutingBlocked(t *testing.T, db *Postgres, key domain.APIKey, session []byte, want time.Time) {
	t.Helper()
	ctx := context.Background()
	account, err := db.GetProviderAccount(ctx, key.ID)
	if err != nil {
		t.Fatal(err)
	}
	route, err := db.ResolveAPIKey(ctx, key.KeyHMAC)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := db.ResolvePinnedAPIKey(ctx, key.KeyHMAC, key.PoolID, key.ID)
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := db.ResolveSessionAccount(ctx, key.ID, session)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []domain.ProviderAccount{account, route.Account, pinned.Account, continuation} {
		if got.CooldownUntil == nil || !got.CooldownUntil.Equal(want) {
			t.Fatalf("effective cooldown=%v want=%v", got.CooldownUntil, want)
		}
	}
	if got, err := db.ListPoolProviderAccounts(ctx, key.PoolID); err != nil || len(got) != 0 {
		t.Fatalf("overloaded pool candidates=%v err=%v", got, err)
	}
	for _, quotaRouting := range []bool{false, true} {
		db.WithCodexQuotaRouting(quotaRouting)
		if _, err := db.ReassignAPIKey(ctx, key.ID, key.PoolID, nil); !errors.Is(err, ErrNoEligibleAccount) {
			t.Fatalf("overloaded account reassigned with quota routing %v: %v", quotaRouting, err)
		}
	}
	if rows, err := db.queries.LockQuotaRoutingCandidates(ctx, storedb.LockQuotaRoutingCandidatesParams{PoolID: key.PoolID, CurrentID: key.ID}); err != nil || len(rows) != 0 {
		t.Fatalf("overloaded quota candidates=%v err=%v", rows, err)
	}
}
