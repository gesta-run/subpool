package modelusage

import (
	"fmt"
	"sort"
	"strings"
)

type ModelRow struct {
	Name, Turns, Share, Color string
	Width                     float64
}

type EmployeeRow struct {
	Name, Turns, TopModel, TopTurns, TopShare string
	ModelCount                                int
	Models                                    []ModelRow
	Tied                                      bool
	TokenCount                                int64
	Tokens, Calls, Agents                     string
	TokenShare                                float64
}

type View struct {
	Window      string
	Enabled     bool
	Unavailable bool
	Employees   []EmployeeRow
	Turns       string
	ModelCount  int
	Leaderboard bool
	Tokens      string
}

func Build(s Snapshot, formatNumber func(int64) string) View {
	v := View{Enabled: true, Employees: []EmployeeRow{}}
	known := map[string]bool{}
	var total, tokens int64
	for _, e := range s.Employees {
		r := employeeRow(e, formatNumber)
		v.Employees = append(v.Employees, r)
		tokens += r.TokenCount
		for _, m := range e.Models {
			total += m.Turns
			if m.Turns > 0 && !unknown(m.Model) {
				known[strings.TrimSpace(m.Model)] = true
			}
		}
	}
	v.Leaderboard = s.TokensAvailable
	if v.Leaderboard {
		v.Tokens = FormatTokens(tokens)
		sort.SliceStable(v.Employees, func(i, j int) bool {
			if v.Employees[i].TokenCount != v.Employees[j].TokenCount {
				return v.Employees[i].TokenCount > v.Employees[j].TokenCount
			}
			return v.Employees[i].Name < v.Employees[j].Name
		})
		for i := range v.Employees {
			if tokens > 0 {
				v.Employees[i].TokenShare = float64(v.Employees[i].TokenCount) * 100 / float64(tokens)
			}
		}
	}
	v.ModelCount = len(known)
	v.Turns = formatNumber(total)
	return v
}

func employeeRow(e Employee, formatNumber func(int64) string) EmployeeRow {
	r := EmployeeRow{Name: strings.TrimSpace(e.Name), Models: []ModelRow{}}
	if r.Name == "" {
		r.Name = e.Email
	}
	if r.Name == "" {
		r.Name = e.ID
	}
	counts := map[string]int64{}
	var total int64
	for _, m := range e.Models {
		name := strings.TrimSpace(m.Model)
		if unknown(name) {
			name = "unknown"
		}
		counts[name] += m.Turns
		r.TokenCount += m.Tokens
		total += m.Turns
	}
	models := make([]Model, 0, len(counts))
	for name, count := range counts {
		if count > 0 {
			models = append(models, Model{Model: name, Turns: count})
		}
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Turns != models[j].Turns {
			return models[i].Turns > models[j].Turns
		}
		return models[i].Model < models[j].Model
	})
	for _, m := range models {
		if !unknown(m.Model) {
			r.ModelCount++
		}
		share := float64(m.Turns) * 100 / float64(total)
		r.Models = append(r.Models, ModelRow{Name: label(m.Model), Turns: formatNumber(m.Turns), Share: fmt.Sprintf("%.1f%%", share), Width: share, Color: color(m.Model)})
	}
	r.Turns = formatNumber(total)
	r.Tokens = FormatTokens(r.TokenCount)
	agents := map[string]int64{}
	for _, a := range e.Agents {
		agents[a.Model] += a.Turns
	}
	names := make([]string, 0, len(agents))
	for name := range agents {
		names = append(names, name)
	}
	sort.Strings(names)
	var parts []string
	for _, name := range names {
		display := name
		switch name {
		case "codex":
			display = "Codex"
		case "claude_code":
			display = "Claude Code"
		case "antigravity":
			display = "Antigravity"
		}
		parts = append(parts, display+" "+formatNumber(agents[name]))
	}
	r.Agents = strings.Join(parts, " · ")
	if len(r.Models) > 0 {
		r.TopModel, r.TopTurns, r.TopShare = r.Models[0].Name, r.Models[0].Turns, r.Models[0].Share
		r.Tied = len(models) > 1 && models[0].Turns == models[1].Turns
	}
	return r
}

func FormatTokens(n int64) string {
	if n >= 1_000_000_000 {
		return fmt.Sprintf("%.2fB", float64(n)/1e9)
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.2fK", float64(n)/1e3)
	}
	return fmt.Sprintf("%d", n)
}

func unknown(name string) bool {
	return strings.TrimSpace(name) == "" || strings.EqualFold(strings.TrimSpace(name), "unknown")
}

func label(name string) string {
	switch name {
	case "gpt-6.1-sol":
		return "GPT-6.1 Sol"
	case "gpt-6.2-sol":
		return "GPT-6.2 Sol"
	case "gpt-6.3-astra":
		return "GPT-6.3 Astra"
	case "gpt-6.2-astra":
		return "GPT-6.2 Astra"
	case "claude-opus-5-5":
		return "Claude Opus 5.5"
	case "claude-haiku-5-5":
		return "Claude Haiku 5.5"
	case "gpt-6.1-terra":
		return "GPT-6.1 Terra"
	case "gpt-6-astra":
		return "GPT-6 Astra"
	case "gpt-6-luna":
		return "GPT-6 Luna"
	case "unknown":
		return "Model not recorded"
	default:
		return name
	}
}

func color(name string) string {
	switch name {
	case "gpt-6.1-sol":
		return "#0768fa"
	case "gpt-6.1-terra":
		return "#168377"
	case "gpt-6-astra":
		return "#885cc4"
	case "gpt-6-luna":
		return "#b27c21"
	default:
		return "#8791a2"
	}
}
