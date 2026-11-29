package reporting

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

func TestReportShowsSuccessfulReadWithLastKnownGrantBalance(t *testing.T) {
	now := time.Unix(1900000000, 0)
	saved := now.Add(-20 * time.Hour)
	account := Account{CheckedAt: saved, Snapshot: []byte(fmt.Sprintf(
		`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"granted_usd":50},"costs_behind_checked_at":%d}`, now.Unix()))}
	row := Row{}
	if !fillOpenAIBalance(&row, account, now, time.UTC) || row.Remaining != "75%" ||
		row.BalanceUpdated != "Last updated "+saved.UTC().Format("2006-01-02 · 15:04") ||
		row.BalanceStatus != "Billing refresh succeeded · Costs data is behind; showing the last known balance" {
		t.Fatalf("unexpected status for a successful read with lagging Costs: %+v", row)
	}
	account.QuotaError = "quota_probe_rate_limited"
	fillOpenAIBalance(&row, account, now, time.UTC)
	if !strings.Contains(row.BalanceStatus, "429") {
		t.Fatal("a more recent error must supersede successful reads")
	}
}

func TestEmailShowsGrantCapacityAndLabelsStaleAuthorization(t *testing.T) {
	// All values are illustrative and unrelated to live accounts.
	now := time.Unix(1800000000, 0)
	account := Account{Name: "Example API", CheckedAt: now, Snapshot: []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"granted_usd":50,"used_usd":12.5,"expires_at":1800001000}}`)}
	for _, stale := range []bool{false, true} {
		if stale {
			account.QuotaError = "quota_authorization_expired"
			account.CheckedAt = now.Add(-time.Hour)
		}
		r := NewReport(fixtureConfig(), []Account{account}, now.Add(-time.Hour), now, now, false, 0)
		m, err := Render(fixtureConfig(), r)
		if err != nil {
			t.Fatal(err)
		}
		for _, body := range []string{m.HTML, m.Text} {
			if !strings.Contains(body, "75%") || !strings.Contains(body, "$37.50 of $50.00 granted") || !strings.Contains(body, "Credits expire") || !strings.Contains(body, "Updated") {
				t.Fatal("balance details missing")
			}
			if stale && !strings.Contains(body, "Billing refresh failed · Reconnect billing · Last known balance") {
				t.Fatal("stale amount presented as current")
			}
			if !stale && !strings.Contains(body, "Billing refresh succeeded") {
				t.Fatal("successful billing refresh not reported")
			}
		}
		if r.Rows[0].HideBar || r.Rows[0].Bar != 75 {
			t.Fatal("grant percentage bar missing")
		}
	}
	account.QuotaError = ""
	account.CheckedAt = now
	account.Snapshot = []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":0}}`)
	r := NewReport(fixtureConfig(), []Account{account}, now, now, now, false, 0)
	if r.Rows[0].Remaining != "$0.00" || !r.Rows[0].HideBar {
		t.Fatal("a snapshot without a grant total should show only its dollar value")
	}
}

func TestMissingBalanceIsNeverReportedAsZero(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, raw := range []string{`{"plan_type":"openai_api_credits"}`, `{"plan_type":"openai_api_credits","balance":{}}`} {
		row := Row{Remaining: "Unavailable"}
		if !fillOpenAIBalance(&row, Account{Snapshot: []byte(raw), CheckedAt: now}, now, time.UTC) || row.Remaining != "Unavailable" {
			t.Fatal("missing balance became zero")
		}
	}
}

func TestEstimatedBalanceIsLabeledInBothEmailFormats(t *testing.T) {
	now := time.Unix(1800200000, 0)
	account := Account{Name: "Illustrative API", CheckedAt: now, Snapshot: []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true,"usage_through":1800172800,"expires_at":1800600000}}`)}
	r := NewReport(fixtureConfig(), []Account{account}, now.Add(-time.Hour), now, now, false, 0)
	m, err := Render(fixtureConfig(), r)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{m.HTML, m.Text} {
		if !strings.Contains(body, "Estimated") || !strings.Contains(body, "Costs through") || !strings.Contains(body, "$37.50") {
			t.Fatal("estimate source or amount missing")
		}
	}
}

func TestCostsPollingCadenceAndRateLimitAreReportedTruthfully(t *testing.T) {
	now := time.Unix(1800200000, 0)
	account := Account{Name: "Example API", CheckedAt: now.Add(-15 * time.Hour), Snapshot: []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true}}`)}
	row := Row{}
	fillOpenAIBalance(&row, account, now, time.UTC)
	if row.BalanceStatus != "Billing refresh succeeded" {
		t.Fatal("normal Costs polling interval reported as refresh failure")
	}
	account.QuotaError = "quota_probe_rate_limited"
	row = Row{}
	fillOpenAIBalance(&row, account, now, time.UTC)
	if row.BalanceStatus != "Billing refresh failed · OpenAI rate limit (429) · Last known balance" || row.Remaining != "$37.50" {
		t.Fatal("transient rate limit did not report a failed refresh with the last known balance")
	}
	account.CheckedAt = now.Add(-2*time.Hour - time.Second)
	row = Row{}
	fillOpenAIBalance(&row, account, now, time.UTC)
	if row.BalanceStatus != "Billing refresh failed · OpenAI rate limit (429) · Last known balance" || row.Remaining != "$37.50" {
		t.Fatal("rate limit was hidden or the last estimate was dropped")
	}
	account.QuotaError = ""
	account.CheckedAt = now.Add(-openaibilling.SnapshotFreshFor - time.Minute)
	row = Row{}
	fillOpenAIBalance(&row, account, now, time.UTC)
	if row.BalanceStatus != "Billing refresh failed · Last known balance" {
		t.Fatal("stale data was presented as fresh")
	}
}

func TestExhaustedGrantBalanceIsNotReportedAsAvailable(t *testing.T) {
	now := time.Unix(1800200000, 0)
	account := Account{Status: "exhausted", CheckedAt: now}
	for _, tc := range []struct{ snapshot, remaining, status string }{
		{`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true}}`, "Unavailable", "Balance verification required"},
		{`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true},"grant_depleted_at":1800199990}`, "0%", "Credit Grants verified"},
	} {
		account.Snapshot = []byte(tc.snapshot)
		row := Row{}
		if !fillOpenAIBalance(&row, account, now, time.UTC) || row.Remaining != tc.remaining ||
			row.BalanceEstimated || !strings.Contains(row.BalanceUpdated+" "+row.BalanceStatus, tc.status) ||
			strings.Contains(row.BalanceStatus, "Previous Costs estimate $37.50") != (tc.remaining == "Unavailable") {
			t.Fatalf("incorrect report for exhausted grant: %+v", row)
		}
	}
}
