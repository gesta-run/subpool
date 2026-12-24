package openaibilling

import (
	"encoding/json"
	"math"
	"time"
)

// PromotionalBudget accepts an unexpired cached promotional grant. Billing
// estimates do not replace the upstream account's disabled paid billing policy.
// Balances are read only twice a day, so one inconclusive read must not take a
// funded grant out of routing until the next slot.
func PromotionalBudget(raw []byte, checked *time.Time, quotaError string, now time.Time) (Balance, bool) {
	var snapshot Snapshot
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.PlanType != PlanType || snapshot.GrantDepletedAt > 0 {
		return Balance{}, false
	}
	b := snapshot.Balance
	if checked == nil || checked.After(now) ||
		!keepsCachedGrant(quotaError) ||
		b.ExpiresAt <= now.Unix() || b.Granted <= 0 || b.Remaining <= 0 ||
		b.Remaining > b.Granted || b.PaidAvailable != 0 ||
		math.IsNaN(b.Remaining) || math.IsInf(b.Remaining, 0) ||
		math.IsNaN(b.Granted) || math.IsInf(b.Granted, 0) {
		return Balance{}, false
	}
	return b, true
}

// keepsCachedGrant reports whether a billing error says nothing about the grant
// itself. Rejected authorization and unknown errors still fail closed.
func keepsCachedGrant(quotaError string) bool {
	switch quotaError {
	case "", "quota_probe_rate_limited", "quota_unavailable", "invalid_usage_response":
		return true
	default:
		return false
	}
}
