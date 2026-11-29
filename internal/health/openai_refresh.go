package health

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

const (
	billingRequestSpacing = time.Minute
	maxBillingBackoff     = 4 * time.Hour
)

type billingPoll struct {
	identity        [32]byte
	retryAt         time.Time
	nextScheduledAt time.Time
	backoff         time.Duration
}

func billingIdentity(credentials openaibilling.Credentials) [32]byte {
	raw, _ := json.Marshal(credentials)
	return sha256.Sum256(raw)
}

// Successful snapshots live in the existing account row. Skipping a poll must
// preserve both its actual fetch timestamp and any outstanding quota error.
func (c *Checker) claimBillingPoll(account domain.ProviderAccount, credentials openaibilling.Credentials, force bool) bool {
	c.billingMu.Lock()
	defer c.billingMu.Unlock()
	now := c.now()
	if c.billingInFlight || now.Before(c.nextBillingRequestAt) {
		return false
	}
	identity := billingIdentity(credentials)
	poll := c.billingPolls[account.ID]
	if poll.identity != identity {
		poll = billingPoll{identity: identity}
	}
	if now.Before(poll.retryAt) || (!force && now.Before(poll.nextScheduledAt)) {
		return false
	}
	if !force && account.LastQuotaErrorCode == "" && account.QuotaCheckedAt != nil && !account.QuotaCheckedAt.After(now) && now.Sub(*account.QuotaCheckedAt) < openaibilling.RefreshInterval {
		var snapshot openaibilling.Snapshot
		if json.Unmarshal(account.QuotaSnapshot, &snapshot) == nil && snapshot.PlanType == openaibilling.PlanType && (snapshot.Balance.ExpiresAt == 0 || snapshot.Balance.ExpiresAt > now.Unix()) {
			return false
		}
	}
	if c.billingPolls == nil {
		c.billingPolls = make(map[string]billingPoll)
	}
	c.billingInFlight = true
	c.billingPolls[account.ID] = poll
	return true
}

func (c *Checker) finishBillingPoll(accountID string, credentials openaibilling.Credentials, err error) {
	c.billingMu.Lock()
	defer c.billingMu.Unlock()
	poll := c.billingPolls[accountID]
	if poll.identity != billingIdentity(credentials) {
		return
	}
	now := c.now()
	c.billingInFlight = false
	c.nextBillingRequestAt = now.Add(billingRequestSpacing)
	var limited *openaibilling.RateLimitError
	if errors.As(err, &limited) {
		poll.backoff = min(max(poll.backoff*2, openaibilling.RefreshInterval), maxBillingBackoff)
		poll.retryAt = now.Add(max(poll.backoff, limited.RetryAfter))
	} else {
		poll.backoff = 0
		poll.retryAt = time.Time{}
		if err == nil {
			// A successful Costs request may leave the quota snapshot
			// unchanged when the reported costs are behind the saved balance.
			poll.nextScheduledAt = now.Add(openaibilling.RefreshInterval)
		}
	}
	c.billingPolls[accountID] = poll
}
