package reporting

import (
	"strings"
	"testing"
	"time"
)

func TestEmailShowsGrantCapacityAndLastUpdate(t *testing.T) {
	now := time.Unix(1800000000, 0)
	savedAt := now.Add(-20 * time.Hour)
	account := Account{Name: "Example API", CheckedAt: savedAt, Snapshot: []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"granted_usd":50,"used_usd":12.5,"expires_at":1800001000}}`)}
	r := NewReport(fixtureConfig(), []Account{account}, now.Add(-time.Hour), now, now, false, 0)
	m, err := Render(fixtureConfig(), r)
	if err != nil {
		t.Fatal(err)
	}
	asOf := "Last updated " + savedAt.In(fixtureConfig().Location).Format("2006-01-02 · 15:04")
	for _, body := range []string{m.HTML, m.Text} {
		if !strings.Contains(body, "75%") || !strings.Contains(body, "Credits expire") || !strings.Contains(body, asOf) {
			t.Fatal("grant percentage or saved update time missing")
		}
		if strings.Contains(body, "Billing refresh") {
			t.Fatal("billing diagnostics appeared in the report")
		}
	}
	if r.Rows[0].HideBar || r.Rows[0].Bar != 75 {
		t.Fatal("grant percentage bar missing")
	}
	account.CheckedAt = now
	account.Snapshot = []byte(`{"plan_type":"openai_api_credits","balance":{"remaining_usd":0}}`)
	r = NewReport(fixtureConfig(), []Account{account}, now, now, now, false, 0)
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
		if !strings.Contains(body, "Estimated") || !strings.Contains(body, "Last updated") || !strings.Contains(body, "$37.50") {
			t.Fatal("estimate source or amount missing")
		}
	}
}

func TestExhaustedGrantBalanceIsNotReportedAsAvailable(t *testing.T) {
	now := time.Unix(1800200000, 0)
	account := Account{Status: "exhausted", CheckedAt: now}
	for _, tc := range []struct{ snapshot, remaining string }{
		{`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true}}`, "Unavailable"},
		{`{"plan_type":"openai_api_credits","balance":{"remaining_usd":37.5,"estimated":true},"grant_depleted_at":1800199990}`, "0%"},
	} {
		account.Snapshot = []byte(tc.snapshot)
		row := Row{}
		if !fillOpenAIBalance(&row, account, now, time.UTC) || row.Remaining != tc.remaining ||
			row.BalanceEstimated || (row.BalanceUpdated == "") != (tc.remaining == "Unavailable") {
			t.Fatalf("incorrect report for exhausted grant: %+v", row)
		}
	}
}
