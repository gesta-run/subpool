package health

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

const (
	billingRequestSpacing = time.Minute
	billingRateLimitDelay = 30 * time.Minute
)

var beijingTime = time.FixedZone("Beijing", 8*60*60)

func openAIBillingSlot(now time.Time) *time.Time {
	local := now.In(beijingTime)
	hour := local.Hour()
	if (hour != 9 && hour != 17) || local.Minute() >= int(openaibilling.PollWindow/time.Minute) {
		return nil
	}
	slot := time.Date(local.Year(), local.Month(), local.Day(), hour, 0, 0, 0, beijingTime)
	return &slot
}

func (c *Checker) claimBillingPoll(ctx context.Context, account domain.ProviderAccount, manual bool) bool {
	now := c.now()
	slot := openAIBillingSlot(now)
	if slot == nil && !manual {
		return false
	}
	if slot != nil && account.QuotaCheckedAt != nil && !account.QuotaCheckedAt.After(now) && !account.QuotaCheckedAt.Before(*slot) {
		return false
	}

	c.billingMu.Lock()
	defer c.billingMu.Unlock()
	if c.billingInFlight || now.Before(c.nextBillingRequestAt) {
		return false
	}
	// Claim before the upstream call so failures and process restarts cannot
	// trigger a second scheduled read of the same account in the same slot.
	claimed, err := c.store.ClaimOpenAIBillingPoll(ctx, account.ID, slot, now)
	if err != nil {
		slog.Error("OpenAI billing poll claim failed", "account_id", account.ID, "error", err)
		return false
	}
	c.billingInFlight = claimed
	return claimed
}

func (c *Checker) finishBillingPoll(ctx context.Context, accountID string, err error) {
	c.billingMu.Lock()
	defer c.billingMu.Unlock()
	now := c.now()
	c.billingInFlight = false
	c.nextBillingRequestAt = now.Add(billingRequestSpacing)
	var limited *openaibilling.RateLimitError
	if errors.As(err, &limited) {
		retryAt := now.Add(max(billingRateLimitDelay, limited.RetryAfter))
		if saveErr := c.store.DeferOpenAIBillingPoll(ctx, accountID, retryAt); saveErr != nil {
			slog.Error("OpenAI billing retry time save failed", "account_id", accountID, "error", saveErr)
		}
	}
}
