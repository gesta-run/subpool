package store

import (
	"context"
	"log/slog"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/store/storedb"
)

const (
	providerOverloadThreshold = 5
	providerOverloadWindow    = time.Minute
	providerOverloadCooldown  = 30 * time.Minute
)

// RecordProviderOverload counts failed upstream attempts across service instances.
// Successful quota probes do not clear this rolling window or shorten its cooldown.
func (p *Postgres) RecordProviderOverload(ctx context.Context, accountID string, now time.Time) (*time.Time, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, wrapDB("begin provider overload", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := p.queries.WithTx(tx)
	account, err := q.LockProviderOverloadAccount(ctx, accountID)
	if err != nil {
		return nil, wrapDB("lock overloaded provider", err)
	}
	if account.Status != domain.AccountActive && account.Status != domain.AccountCoolingDown ||
		account.Status == domain.AccountCoolingDown && (!account.CooldownUntil.Valid || now.Before(account.CooldownUntil.Time)) ||
		account.OverloadCooldownUntil.Valid && now.Before(account.OverloadCooldownUntil.Time) {
		return nil, nil
	}
	failures, err := q.RecordProviderOverloadFailure(ctx, storedb.RecordProviderOverloadFailureParams{
		ProviderAccountID: accountID, Now: dbTime(now), WindowStart: dbTime(now.Add(-providerOverloadWindow)),
	})
	if err != nil {
		return nil, wrapDB("record provider overload", err)
	}
	var until *time.Time
	if failures >= providerOverloadThreshold {
		cooldown := now.Add(providerOverloadCooldown)
		until = &cooldown
		if _, err = q.UpdateProviderStatus(ctx, storedb.UpdateProviderStatusParams{
			ID: accountID, Status: domain.AccountCoolingDown, CooldownUntil: dbTime(cooldown),
		}); err != nil {
			return nil, wrapDB("cool down overloaded provider", err)
		}
		if err = q.SetProviderOverloadCooldown(ctx, storedb.SetProviderOverloadCooldownParams{
			ProviderAccountID: accountID, CooldownUntil: dbTime(cooldown),
		}); err != nil {
			return nil, wrapDB("save provider overload deadline", err)
		}
		if err = q.ClearProviderOverloadFailures(ctx, accountID); err != nil {
			return nil, wrapDB("clear provider overload window", err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, wrapDB("commit provider overload", err)
	}
	// Only operational metadata is logged; upstream payloads and credentials are excluded.
	slog.Warn("provider overload recorded", "account_id", accountID, "failures", failures,
		"window", providerOverloadWindow, "cooldown_until", until)
	return until, nil
}
