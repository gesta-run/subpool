package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

func testPromotionalQuota(now time.Time, remaining float64, expires time.Duration) []byte {
	raw, _ := json.Marshal(openaibilling.Snapshot{PlanType: openaibilling.PlanType, Balance: openaibilling.Balance{Granted: 50, Remaining: remaining, ExpiresAt: now.Add(expires).Unix(), Estimated: true}})
	return raw
}

func TestPromotionalRoutingExpiryPriority(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sub, _ := quotaRoutingBudget(testCreditQuota(now, 99, "500"), &now, "", now)
	credits, _ := quotaRoutingBudget(testCreditQuota(now, 100, "500"), &now, "", now)
	api, ok := quotaRoutingBudget(testPromotionalQuota(now, 5, time.Hour), &now, "", now)
	if !ok || !api.apiCredits || !api.expiring {
		t.Fatal("valid grant rejected")
	}
	later, _ := quotaRoutingBudget(testPromotionalQuota(now, 40, 2*time.Hour), &now, "", now)
	atLimit, _ := quotaRoutingBudget(testPromotionalQuota(now, 8, 72*time.Hour), &now, "", now)
	outside, _ := quotaRoutingBudget(testPromotionalQuota(now, 8, 72*time.Hour+time.Second), &now, "", now)
	for _, pair := range [][2]quotaBudget{{api, later}, {atLimit, sub}, {sub, outside}, {outside, credits}} {
		if !pair[0].preferredTo(pair[1], 100, 0, true) || pair[1].preferredTo(pair[0], 0, 100, true) {
			t.Fatalf("unexpected priority for %+v over %+v", pair[0], pair[1])
		}
	}
	stale := now.Add(-25 * time.Hour)
	if budget, ok := quotaRoutingBudget(testPromotionalQuota(now, 5, time.Hour), &stale, "quota_probe_rate_limited", now); !ok || !budget.expiring {
		t.Fatal("billing rate limit blocked an unexpired grant")
	}
	for _, raw := range [][]byte{testPromotionalQuota(now, 0, time.Hour), testPromotionalQuota(now, 5, -time.Second)} {
		if _, ok := quotaRoutingBudget(raw, &now, "", now); ok {
			t.Fatal("invalid grant accepted")
		}
	}
}
