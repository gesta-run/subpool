package store

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/id"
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
