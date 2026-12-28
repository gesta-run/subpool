package reporting

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"

	"github.com/gesta-run/subpool/internal/reporting/modelusage"
)

//go:embed template.html
var emailTemplateSource string

var emailTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"formatNumber":       number,
	"rank":               func(i int) int { return i + 1 },
	"allResetsSucceeded": allResetsSucceeded,
	"compactCapacity":    compactCapacity,
}).Parse(emailTemplateSource))

func allResetsSucceeded(results []ResetResult) bool {
	if len(results) == 0 {
		return false
	}
	for _, result := range results {
		if result.Outcome != "succeeded" {
			return false
		}
	}
	return true
}

func compactCapacity(value string) string {
	if strings.HasSuffix(value, ".0%") {
		return strings.TrimSuffix(value, ".0%") + "%"
	}
	return value
}

func Render(c Config, r Report) (Message, error) {
	var html bytes.Buffer
	if err := emailTemplate.Execute(&html, r); err != nil {
		return Message{}, err
	}
	var text strings.Builder
	if r.NoticeTitle != "" {
		fmt.Fprintf(&text, "%s\n%s\n\n", r.NoticeTitle, r.Notice)
	}
	fmt.Fprintf(&text, "Team usage overview\n%s · %s · %s\n\n", r.Date, r.Window, r.Zone)
	if r.Partial {
		text.WriteString("Partial first-day report: only the reporting window below is included. Earlier requests are not included.\n\n")
	}
	if r.ModelUsage.Leaderboard {
		fmt.Fprintf(&text, "%s recorded tokens · %s turns · %s SubPool calls\n\nTeam leaderboard\n", r.ModelUsage.Tokens, r.ModelUsage.Turns, number(r.Total))
		for i, e := range r.ModelUsage.Employees {
			fmt.Fprintf(&text, "%d. %s · %s tokens · %s turns · %s SubPool calls\n", i+1, e.Name, e.Tokens, e.Turns, e.Calls)
			if len(e.Models) > 0 {
				fmt.Fprintf(&text, "   %d models · %s · %s of turns\n", e.ModelCount, e.TopModel, e.TopShare)
			}
			if e.Agents != "" {
				fmt.Fprintln(&text, "   "+e.Agents)
			}
		}
		text.WriteString("Recorded tokens include cache reads and writes and captured direct usage.\n\nAccount capacity\n")
	}
	for _, a := range r.Rows {
		accountTitle := a.Name
		if a.Plan != "" {
			accountTitle += " · " + a.Plan
		}
		fmt.Fprintf(&text, "%s: %s · %s | Capacity left: %s", accountTitle, a.Requests, a.Share, a.Remaining)
		if a.Reset != "" {
			fmt.Fprintf(&text, " | %s", a.Reset)
		}
		fmt.Fprintln(&text)
		if a.BalanceUpdated != "" {
			fmt.Fprintf(&text, "  %s\n", a.BalanceUpdated)
		}
		if a.AICredits != "" {
			fmt.Fprintf(&text, "  %s AI credits · %s reset credits\n", a.AICredits, a.ResetCredits)
			if a.CreditExpiry != "" {
				fmt.Fprintln(&text, "  "+a.CreditExpiry)
			}
		}
		if !r.ModelUsage.Leaderboard {
			for _, employee := range a.Employees {
				fmt.Fprintf(&text, "  %s: %s · %s\n", employee.Name, employee.Requests, employee.Share)
			}
		}
	}
	fmt.Fprintf(&text, "\n%s recorded calls in this reporting window.\n", number(r.Total))
	if r.ModelUsage.Leaderboard {
		if len(r.OtherCallers) > 0 {
			text.WriteString("\nAutomation & other callers\n")
			for _, c := range r.OtherCallers {
				fmt.Fprintf(&text, "%s: %s SubPool calls\n", c.Name, c.Requests)
			}
		}
	} else {
		writeModelUsageText(&text, r.ModelUsage)
	}
	fmt.Fprintf(&text, "\nReporting window: %s · %s\nCounts cover recorded calls through currently enabled SubPool accounts. Employee percentages are within each account; shared keys identify the key owner. Direct usage outside SubPool is excluded. Remaining capacity includes direct usage.\n", r.Window, r.Zone)
	if r.Unattributed > 0 {
		fmt.Fprintf(&text, "Calls without retained account attribution: %s (%s). These are included in the total and percentage denominator.\n", number(r.Unattributed), r.UnattributedShare)
	}
	if r.Partial {
		text.WriteString("First report: earlier requests before tracking started are not included.\n")
	}
	text.WriteString("\nOpen SubPool: " + r.URL)
	return Message{From: c.From, To: c.To, Subject: "SubPool · Team usage overview · " + r.Date, HTML: html.String(), Text: text.String()}, nil
}

func writeModelUsageText(text *strings.Builder, v modelusage.View) {
	if !v.Enabled {
		return
	}
	text.WriteString("\nModels used by the team\nRecorded by Gesta; includes captured direct usage.\n")
	if v.Window != "" {
		fmt.Fprintf(text, "Model reporting window: %s\n", v.Window)
	}
	if v.Unavailable {
		text.WriteString("Employee model usage unavailable. Account request counts above are unaffected.\n")
		return
	}
	fmt.Fprintf(text, "%s recorded turns · %d models\n", v.Turns, v.ModelCount)
	for _, e := range v.Employees {
		fmt.Fprintf(text, "\n%s: %d models · %s turns\n", e.Name, e.ModelCount, e.Turns)
		if len(e.Models) == 0 {
			text.WriteString("No turns recorded in this window.\n")
			continue
		}
		fmt.Fprintf(text, "Most used%s: %s · %s · %s\n", map[bool]string{true: " (tie)", false: ""}[e.Tied], e.TopModel, e.TopTurns, e.TopShare)
		for _, m := range e.Models {
			fmt.Fprintf(text, "  %s: %s · %s\n", m.Name, m.Turns, m.Share)
		}
	}
	text.WriteString("Model shares are within each employee's recorded turns. Gesta turns and SubPool API requests are separate metrics. Missing models remain in the share denominator and are not counted as distinct known models.\n")
}
