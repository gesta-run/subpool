package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/id"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

func TestOpenAIBillingPollClaimsSurviveSeparateStoreInstances(t *testing.T) {
	url := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	accountID, err := id.New()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(accountID))
	account := domain.ProviderAccount{
		ID: accountID, Provider: domain.ProviderOpenAICompatible, CredentialType: domain.CredentialAPIKey,
		DisplayName: "Example billing account", SubjectHMAC: digest[:], CredentialCiphertext: []byte("example"),
		CredentialVersion: 1, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy,
	}
	if err := db.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.DeleteProviderAccount(ctx, accountID) }()
	second, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	morning := time.Date(2027, 1, 16, 1, 0, 0, 0, time.UTC)
	claim := func(store *Postgres, slot *time.Time, now time.Time, want bool) {
		t.Helper()
		if got, err := store.ClaimOpenAIBillingPoll(ctx, accountID, slot, now); err != nil || got != want {
			t.Fatalf("claim for slot %v at %s = %t, %v; want %t", slot, now, got, err, want)
		}
	}
	claim(db, &morning, morning, true)
	claim(second, &morning, morning.Add(time.Minute), false)
	after := morning.Add(8 * time.Hour)
	if err := db.DeferOpenAIBillingPoll(ctx, accountID, after.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	claim(second, &after, after, false)
	claim(second, nil, after, false)
	nextMorning := morning.AddDate(0, 0, 1)
	claim(second, &nextMorning, nextMorning, true)
}

func TestMarkOpenAICostsBehindPreservesSavedBalance(t *testing.T) {
	url := os.Getenv("SUBPOOL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SUBPOOL_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	accountID, err := id.New()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(accountID))
	savedAt := time.Date(2030, 2, 6, 10, 0, 0, 0, time.UTC)
	readAt := savedAt.Add(time.Hour)
	account := domain.ProviderAccount{
		ID: accountID, Provider: domain.ProviderOpenAICompatible, CredentialType: domain.CredentialAPIKey,
		DisplayName: "Example account with stale Costs", SubjectHMAC: digest[:], CredentialCiphertext: []byte("example"),
		CredentialVersion: 1, Status: domain.AccountActive, HealthStatus: domain.HealthHealthy,
		QuotaSnapshot:  []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5}}`),
		QuotaCheckedAt: &savedAt, LastQuotaErrorCode: "quota_probe_rate_limited",
	}
	if err := db.CreateProviderAccount(ctx, account); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.DeleteProviderAccount(ctx, accountID) }()
	if err := db.MarkOpenAICostsBehind(ctx, accountID, account.CredentialVersion, savedAt.Add(-time.Minute), readAt); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetProviderAccount(ctx, accountID); err != nil || got.LastQuotaErrorCode != account.LastQuotaErrorCode {
		t.Fatalf("outdated read changed the current refresh state: %v", err)
	}
	if err := db.MarkOpenAICostsBehind(ctx, accountID, account.CredentialVersion, savedAt, readAt); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetProviderAccount(ctx, accountID)
	if err != nil || got.QuotaCheckedAt == nil || !got.QuotaCheckedAt.Equal(savedAt) || got.LastQuotaErrorCode != "" {
		t.Fatalf("last good balance timestamp or billing error was incorrect: %v", err)
	}
	var snapshot openaibilling.Snapshot
	if err := json.Unmarshal(got.QuotaSnapshot, &snapshot); err != nil ||
		snapshot.CostsBehindCheckedAt != readAt.Unix() || snapshot.Balance.Remaining != 37.5 {
		t.Fatalf("successful read changed the saved balance: %v", err)
	}
}
