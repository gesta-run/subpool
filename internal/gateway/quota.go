package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/bailian"
	"github.com/gesta-run/subpool/internal/provider/codex"
	"github.com/gesta-run/subpool/internal/provider/copilot"
	"github.com/gesta-run/subpool/internal/provider/openaibilling"
)

const quotaStaleThreshold = 15 * time.Minute

type quotaResponse struct {
	Object          string                `json:"object"`
	CheckedAt       time.Time             `json:"checked_at"`
	Pool            quotaPoolSummary      `json:"pool"`
	APIKey          quotaAPIKeySummary    `json:"api_key"`
	Quota           poolQuotaSummary      `json:"quota"`
	AssignedAccount *assignedAccountQuota `json:"assigned_account,omitempty"`
}

type quotaPoolSummary struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Provider          string `json:"provider"`
	AccountsTotal     int    `json:"accounts_total"`
	AccountsAvailable int    `json:"accounts_available"`
	AccountsWithQuota int    `json:"accounts_with_quota"`
}

type quotaAPIKeySummary struct {
	ID        string           `json:"id"`
	KeyHint   string           `json:"key_hint"`
	RateLimit int              `json:"rate_limit"`
	ExpiresAt *time.Time       `json:"expires_at,omitempty"`
	Usage     quotaAPIKeyUsage `json:"usage"`
}

type quotaAPIKeyUsage struct {
	Today domain.UsageTotals `json:"today"`
	Total domain.UsageTotals `json:"total"`
}

type quotaWindow struct {
	UsedPercent      float64 `json:"used_percent"`
	RemainingPercent float64 `json:"remaining_percent"`
	WindowSeconds    int64   `json:"window_seconds"`
	ResetAt          int64   `json:"reset_at,omitempty"`
}

type poolQuotaWindow struct {
	UsedPercent       float64 `json:"used_percent"`
	RemainingPercent  float64 `json:"remaining_percent"`
	WindowSeconds     int64   `json:"window_seconds"`
	ResetAt           int64   `json:"reset_at,omitempty"`
	AccountsReporting int     `json:"accounts_reporting"`
}

type poolCodexCredits struct {
	HasCredits bool    `json:"has_credits"`
	Unlimited  bool    `json:"unlimited"`
	Remaining  float64 `json:"remaining"`
	Unit       string  `json:"unit"`
}

type poolCopilotCredits struct {
	Used             float64 `json:"used"`
	Entitlement      float64 `json:"entitlement"`
	Remaining        float64 `json:"remaining"`
	RemainingPercent float64 `json:"remaining_percent"`
	Unlimited        bool    `json:"unlimited"`
	ResetAt          int64   `json:"reset_at,omitempty"`
}

type poolOpenAIAPICredits struct {
	GrantedUSD       float64 `json:"granted_usd"`
	UsedUSD          float64 `json:"used_usd"`
	RemainingUSD     float64 `json:"remaining_usd"`
	PaidAvailableUSD float64 `json:"paid_available_usd,omitempty"`
	ExpiresAt        int64   `json:"expires_at,omitempty"`
	Estimated        bool    `json:"estimated,omitempty"`
}

type poolQuotaSummary struct {
	PlanTypes        []string              `json:"plan_types,omitempty"`
	UsageAllowed     bool                  `json:"usage_allowed"`
	FiveHour         *poolQuotaWindow      `json:"five_hour,omitempty"`
	Weekly           *poolQuotaWindow      `json:"weekly,omitempty"`
	Monthly          *poolQuotaWindow      `json:"monthly,omitempty"`
	Credits          *poolCodexCredits     `json:"credits,omitempty"`
	CopilotCredits   *poolCopilotCredits   `json:"copilot_credits,omitempty"`
	OpenAIAPICredits *poolOpenAIAPICredits `json:"openai_api_credits,omitempty"`
}

type assignedAccountQuota struct {
	Provider         string                `json:"provider"`
	CredentialType   string                `json:"credential_type,omitempty"`
	Status           string                `json:"status"`
	HealthStatus     string                `json:"health_status"`
	Available        bool                  `json:"available"`
	PlanType         string                `json:"plan_type,omitempty"`
	UsageAllowed     *bool                 `json:"usage_allowed,omitempty"`
	QuotaCheckedAt   *time.Time            `json:"quota_checked_at,omitempty"`
	Stale            bool                  `json:"stale"`
	QuotaErrorCode   string                `json:"quota_error_code,omitempty"`
	CooldownUntil    *time.Time            `json:"cooldown_until,omitempty"`
	FiveHour         *quotaWindow          `json:"five_hour,omitempty"`
	Weekly           *quotaWindow          `json:"weekly,omitempty"`
	Monthly          *quotaWindow          `json:"monthly,omitempty"`
	Credits          *poolCodexCredits     `json:"credits,omitempty"`
	CopilotCredits   *poolCopilotCredits   `json:"copilot_credits,omitempty"`
	OpenAIAPICredits *poolOpenAIAPICredits `json:"openai_api_credits,omitempty"`
}

type httpQuotaResponse struct {
	Version  int                `json:"version"`
	Accounts []httpQuotaAccount `json:"accounts"`
}

type httpQuotaAccount struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	Windows []httpQuotaWindow `json:"windows"`
}

type httpQuotaWindow struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Label       string  `json:"label"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    string  `json:"resetsAt,omitempty"`
}

func (s *Server) handleQuota(w http.ResponseWriter, r *http.Request) {
	route, ok := s.authorize(w, r, quotaReadScope)
	if !ok {
		return
	}
	format := strings.TrimSpace(r.URL.Query().Get("format"))
	if format != "" && format != "subpool" && format != "http-quota" {
		writeOpenAIError(w, http.StatusBadRequest, "format must be subpool or http-quota", "invalid_request_error")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	now := s.now().UTC()

	accounts, err := s.store.ListPoolQuotaAccounts(ctx, route.Pool.ID)
	if err != nil {
		slog.Error("failed to list pool quota accounts", "pool_id", route.Pool.ID, "error", err)
		writeOpenAIError(w, http.StatusServiceUnavailable, "quota state is unavailable", "server_error")
		return
	}

	if format == "http-quota" {
		company, err := s.store.ListProviderAccounts(ctx)
		if err != nil {
			slog.Error("failed to list company quota accounts", "error", err)
			writeOpenAIError(w, http.StatusServiceUnavailable, "quota state is unavailable", "server_error")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, buildHTTPQuotaResponse(accounts, accountsOutsidePool(accounts, company), now))
		return
	}

	poolSummary, quotaSummary, assigned := summarizePoolQuota(route, accounts, now)

	totalUsage, err := s.store.GetUsageTotals(ctx, domain.UsageSummaryFilter{APIKeyID: route.Key.ID})
	if err != nil {
		slog.Error("failed to read API key total usage", "api_key_id", route.Key.ID, "error", err)
		writeOpenAIError(w, http.StatusServiceUnavailable, "usage state is unavailable", "server_error")
		return
	}
	todayStart := now.Truncate(24 * time.Hour)
	todayUsage, err := s.store.GetUsageTotals(ctx, domain.UsageSummaryFilter{APIKeyID: route.Key.ID, From: &todayStart})
	if err != nil {
		slog.Error("failed to read API key daily usage", "api_key_id", route.Key.ID, "error", err)
		writeOpenAIError(w, http.StatusServiceUnavailable, "usage state is unavailable", "server_error")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, quotaResponse{
		Object:    "subpool.quota",
		CheckedAt: now,
		Pool:      poolSummary,
		APIKey: quotaAPIKeySummary{
			ID:        route.Key.ID,
			KeyHint:   route.Key.KeyHint,
			RateLimit: route.Key.RateLimit,
			ExpiresAt: route.Key.ExpiresAt,
			Usage: quotaAPIKeyUsage{
				Today: todayUsage,
				Total: totalUsage,
			},
		},
		Quota:           quotaSummary,
		AssignedAccount: assigned,
	})
}

// accountsOutsidePool returns the enabled company accounts that the caller's
// pool cannot route to.
func accountsOutsidePool(pool, company []domain.ProviderAccount) []domain.ProviderAccount {
	inPool := make(map[string]bool, len(pool))
	for _, account := range pool {
		inPool[account.ID] = true
	}
	var outside []domain.ProviderAccount
	for _, account := range company {
		if !inPool[account.ID] && account.Status != domain.AccountDisabled {
			outside = append(outside, account)
		}
	}
	return outside
}

// buildHTTPQuotaResponse groups the caller's pool accounts by availability and
// lists the remaining company accounts separately, with one row per account
// quota, so every employee sees the same accounts and which ones their key uses.
func buildHTTPQuotaResponse(pool, outside []domain.ProviderAccount, now time.Time) httpQuotaResponse {
	available := httpQuotaAccount{ID: "available", Windows: []httpQuotaWindow{}}
	unavailable := httpQuotaAccount{ID: "unavailable", Windows: []httpQuotaWindow{}}
	notInPool := httpQuotaAccount{ID: "not_in_pool", Windows: []httpQuotaWindow{}}
	windows := func(position int, account domain.ProviderAccount, parsed parsedAccountQuota) []httpQuotaWindow {
		return accountHTTPQuotaWindows(strconv.Itoa(position), httpQuotaAccountName(account, parsed.planType), parsed)
	}
	availableCount := 0
	for i, account := range pool {
		parsed := parseAccountQuota(account)
		if isQuotaAccountAvailable(account, parsed, now) {
			availableCount++
			available.Windows = append(available.Windows, windows(i+1, account, parsed)...)
		} else {
			unavailable.Windows = append(unavailable.Windows, windows(i+1, account, parsed)...)
		}
	}
	for i, account := range outside {
		notInPool.Windows = append(notInPool.Windows, windows(len(pool)+i+1, account, parseAccountQuota(account))...)
	}
	available.Label = "Available (" + strconv.Itoa(availableCount) + ")"
	unavailable.Label = "Unavailable (" + strconv.Itoa(len(pool)-availableCount) + ")"
	notInPool.Label = "Not in your pool (" + strconv.Itoa(len(outside)) + ")"

	groups := make([]httpQuotaAccount, 0, 3)
	if len(pool) > 0 {
		groups = append(groups, available)
	}
	if availableCount < len(pool) {
		groups = append(groups, unavailable)
	}
	if len(outside) > 0 {
		groups = append(groups, notInPool)
	}
	return httpQuotaResponse{Version: 1, Accounts: groups}
}

// httpQuotaAccountName adds the subscription plan to Codex account names.
func httpQuotaAccountName(account domain.ProviderAccount, planType string) string {
	if account.Provider != "" && account.Provider != domain.ProviderCodex {
		return account.DisplayName
	}
	if plan := codexPlanLabel(planType); plan != "" {
		return account.DisplayName + " · " + plan
	}
	return account.DisplayName
}

// codexPlanLabel names a ChatGPT plan with its monthly US list price. Plans
// without a single fixed price keep the upstream name.
func codexPlanLabel(planType string) string {
	switch planType {
	case "plus":
		return "Plus $20"
	case "prolite":
		return "Pro $100"
	case "pro":
		return "Pro $200"
	case "promax":
		return "Pro $500"
	default:
		return planType
	}
}

// accountHTTPQuotaWindows keys windows by list position because upstream
// account IDs must not reach employees.
func accountHTTPQuotaWindows(position, name string, quota parsedAccountQuota) []httpQuotaWindow {
	windows := make([]httpQuotaWindow, 0, 3)
	add := func(id, kind, label string, usedPercent float64, resetAt int64) {
		windows = append(windows, toHTTPQuotaWindow(position+":"+id, kind, name+" · "+label, usedPercent, resetAt))
	}
	if w := quota.fiveHour; w != nil {
		add("five_hour", "session", "5-hour", w.UsedPercent, w.ResetAt)
	}
	if w := quota.weekly; w != nil {
		add("weekly", "weekly", "Weekly", w.UsedPercent, w.ResetAt)
	}
	if w := quota.monthly; w != nil {
		add("monthly", "monthly", "Monthly", w.UsedPercent, w.ResetAt)
	}
	if c := quota.copilotCredits; c != nil && !c.Unlimited && c.Entitlement > 0 {
		add("copilot_credits", "other", "Copilot credits", 100-c.RemainingPercent, c.ResetAt)
	}
	if c := quota.openaiCredits; c != nil && c.GrantedUSD > 0 {
		// Grants expire instead of refilling, and clients show resetsAt as a
		// quota reset, so the expiry belongs in the label.
		label := "API credits"
		if c.ExpiresAt > 0 {
			label += " · expires " + time.Unix(c.ExpiresAt, 0).UTC().Format(time.DateOnly)
		}
		add("openai_api_credits", "other", label, c.UsedUSD/c.GrantedUSD*100, 0)
	}
	return windows
}

func toHTTPQuotaWindow(id, kind, label string, usedPercent float64, resetAt int64) httpQuotaWindow {
	win := httpQuotaWindow{
		ID:          id,
		Kind:        kind,
		Label:       label,
		UsedPercent: round2(clampPercent(usedPercent)),
	}
	if resetAt > 0 {
		win.ResetsAt = time.Unix(resetAt, 0).UTC().Format(time.RFC3339)
	}
	return win
}

type parsedAccountQuota struct {
	hasSnapshot    bool
	planType       string
	usageAllowed   *bool
	fiveHour       *quotaWindow
	weekly         *quotaWindow
	monthly        *quotaWindow
	codexCredits   *poolCodexCredits
	copilotCredits *poolCopilotCredits
	openaiCredits  *poolOpenAIAPICredits
}

func summarizePoolQuota(route domain.KeyRoute, accounts []domain.ProviderAccount, now time.Time) (quotaPoolSummary, poolQuotaSummary, *assignedAccountQuota) {
	poolSummary := quotaPoolSummary{
		ID:            route.Pool.ID,
		Name:          route.Pool.Name,
		Provider:      route.Pool.Provider,
		AccountsTotal: len(accounts),
	}
	planSet := make(map[string]struct{})
	var fiveHourAcc, weeklyAcc, monthlyAcc windowAccumulator
	var codexCreditsAcc codexCreditsAccumulator
	var copilotAcc copilotCreditsAccumulator
	var openaiAcc openAIAPICreditsAccumulator
	var assigned *assignedAccountQuota

	for _, account := range accounts {
		parsed := parseAccountQuota(account)
		available := isQuotaAccountAvailable(account, parsed, now)
		if available {
			poolSummary.AccountsAvailable++
		}
		if parsed.hasSnapshot {
			poolSummary.AccountsWithQuota++
		}
		if parsed.planType != "" {
			planSet[parsed.planType] = struct{}{}
		}
		fiveHourAcc.add(parsed.fiveHour, now)
		weeklyAcc.add(parsed.weekly, now)
		monthlyAcc.add(parsed.monthly, now)
		codexCreditsAcc.add(parsed.codexCredits)
		copilotAcc.add(parsed.copilotCredits, now)
		openaiAcc.add(parsed.openaiCredits, now)

		if route.Account.ID != "" && account.ID == route.Account.ID {
			assigned = buildAssignedAccountQuota(account, parsed, available, now)
		}
	}

	if assigned == nil && route.Account.ID != "" {
		parsed := parseAccountQuota(route.Account)
		available := route.MembershipEnabled && isQuotaAccountAvailable(route.Account, parsed, now)
		assigned = buildAssignedAccountQuota(route.Account, parsed, available, now)
	}

	planTypes := make([]string, 0, len(planSet))
	for plan := range planSet {
		planTypes = append(planTypes, plan)
	}
	sort.Strings(planTypes)

	summary := poolQuotaSummary{
		PlanTypes:        planTypes,
		UsageAllowed:     poolSummary.AccountsAvailable > 0,
		FiveHour:         fiveHourAcc.result(),
		Weekly:           weeklyAcc.result(),
		Monthly:          monthlyAcc.result(),
		Credits:          codexCreditsAcc.result(),
		CopilotCredits:   copilotAcc.result(),
		OpenAIAPICredits: openaiAcc.result(),
	}
	return poolSummary, summary, assigned
}

func buildAssignedAccountQuota(account domain.ProviderAccount, parsed parsedAccountQuota, available bool, now time.Time) *assignedAccountQuota {
	provider := account.Provider
	if provider == "" {
		provider = domain.ProviderCodex
	}
	stale := account.LastQuotaErrorCode != "" || account.QuotaCheckedAt == nil || now.Sub(*account.QuotaCheckedAt) > quotaStaleThreshold
	return &assignedAccountQuota{
		Provider:         provider,
		CredentialType:   account.CredentialType,
		Status:           account.Status,
		HealthStatus:     account.HealthStatus,
		Available:        available,
		PlanType:         parsed.planType,
		UsageAllowed:     parsed.usageAllowed,
		QuotaCheckedAt:   account.QuotaCheckedAt,
		Stale:            stale,
		QuotaErrorCode:   account.LastQuotaErrorCode,
		CooldownUntil:    account.CooldownUntil,
		FiveHour:         parsed.fiveHour,
		Weekly:           parsed.weekly,
		Monthly:          parsed.monthly,
		Credits:          parsed.codexCredits,
		CopilotCredits:   parsed.copilotCredits,
		OpenAIAPICredits: parsed.openaiCredits,
	}
}

func isQuotaAccountAvailable(account domain.ProviderAccount, parsed parsedAccountQuota, now time.Time) bool {
	if !accountHealthy(account, now) {
		return false
	}
	if parsed.usageAllowed != nil && !*parsed.usageAllowed {
		return false
	}
	return true
}

func parseAccountQuota(account domain.ProviderAccount) parsedAccountQuota {
	if len(account.QuotaSnapshot) == 0 {
		return parsedAccountQuota{}
	}
	provider := account.Provider
	if provider == "" {
		provider = domain.ProviderCodex
	}
	switch provider {
	case domain.ProviderCodex:
		var snap codex.UsageSnapshot
		if json.Unmarshal(account.QuotaSnapshot, &snap) != nil {
			return parsedAccountQuota{}
		}
		res := parsedAccountQuota{
			planType:     snap.PlanType,
			usageAllowed: snap.UsageAllowed,
			fiveHour:     toQuotaWindow(snap.FiveHour),
			weekly:       toQuotaWindow(snap.Weekly),
			codexCredits: toCodexCredits(snap.Credits),
		}
		res.hasSnapshot = res.planType != "" || res.usageAllowed != nil || res.fiveHour != nil || res.weekly != nil || res.codexCredits != nil
		return res
	case domain.ProviderCopilot:
		var snap copilot.CreditsSnapshot
		if json.Unmarshal(account.QuotaSnapshot, &snap) != nil {
			return parsedAccountQuota{}
		}
		res := parsedAccountQuota{
			planType:       snap.PlanType,
			usageAllowed:   snap.UsageAllowed,
			copilotCredits: toCopilotCredits(snap.Credits),
		}
		res.hasSnapshot = res.planType != "" || res.usageAllowed != nil || res.copilotCredits != nil
		return res
	case domain.ProviderOpenAICompatible:
		var envelope struct {
			PlanType string `json:"plan_type"`
		}
		if json.Unmarshal(account.QuotaSnapshot, &envelope) != nil {
			return parsedAccountQuota{}
		}
		switch envelope.PlanType {
		case openaibilling.PlanType:
			var snap openaibilling.Snapshot
			if json.Unmarshal(account.QuotaSnapshot, &snap) != nil {
				return parsedAccountQuota{}
			}
			bal := snap.Balance
			remaining := bal.Remaining
			if snap.GrantDepletedAt > 0 {
				remaining = 0
			}
			return parsedAccountQuota{
				hasSnapshot: true,
				planType:    snap.PlanType,
				openaiCredits: &poolOpenAIAPICredits{
					GrantedUSD:       round2(bal.Granted),
					UsedUSD:          round2(bal.Used),
					RemainingUSD:     round2(remaining),
					PaidAvailableUSD: round2(bal.PaidAvailable),
					ExpiresAt:        bal.ExpiresAt,
					Estimated:        bal.Estimated,
				},
			}
		case bailian.PlanType:
			var snap bailian.Snapshot
			if json.Unmarshal(account.QuotaSnapshot, &snap) != nil {
				return parsedAccountQuota{}
			}
			res := parsedAccountQuota{
				planType: snap.PlanType,
				fiveHour: toBailianWindow(snap.FiveHour),
				weekly:   toBailianWindow(snap.Weekly),
				monthly:  toBailianWindow(snap.Monthly),
			}
			res.hasSnapshot = res.planType != "" || res.fiveHour != nil || res.weekly != nil || res.monthly != nil
			return res
		}
	}
	return parsedAccountQuota{}
}

func toQuotaWindow(w *codex.UsageWindow) *quotaWindow {
	if w == nil || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) {
		return nil
	}
	used := clampPercent(w.UsedPercent)
	return &quotaWindow{
		UsedPercent:      round2(used),
		RemainingPercent: round2(100 - used),
		WindowSeconds:    w.WindowSeconds,
		ResetAt:          w.ResetAt,
	}
}

func toBailianWindow(w *bailian.Window) *quotaWindow {
	if w == nil || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) {
		return nil
	}
	used := clampPercent(w.UsedPercent)
	return &quotaWindow{
		UsedPercent:      round2(used),
		RemainingPercent: round2(100 - used),
		WindowSeconds:    w.WindowSeconds,
		ResetAt:          w.ResetAt,
	}
}

func toCodexCredits(c *codex.CreditsSnapshot) *poolCodexCredits {
	if c == nil {
		return nil
	}
	remaining := 0.0
	if c.Balance != nil {
		if parsed, err := strconv.ParseFloat(*c.Balance, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed > 0 {
			remaining = parsed
		}
	}
	return &poolCodexCredits{
		HasCredits: c.HasCredits,
		Unlimited:  c.Unlimited,
		Remaining:  round2(remaining),
		Unit:       "credits",
	}
}

func toCopilotCredits(c *copilot.CreditsQuota) *poolCopilotCredits {
	if c == nil {
		return nil
	}
	return &poolCopilotCredits{
		Used:             round2(c.Used),
		Entitlement:      round2(c.Entitlement),
		Remaining:        round2(c.Remaining),
		RemainingPercent: round2(clampPercent(c.RemainingPercent)),
		Unlimited:        c.Unlimited,
		ResetAt:          c.ResetAt,
	}
}

type windowAccumulator struct {
	count               int
	sumUsed             float64
	windowSeconds       int64
	earliestFutureReset int64
	earliestActiveReset int64
	earliestAnyReset    int64
}

func (a *windowAccumulator) add(w *quotaWindow, now time.Time) {
	if w == nil {
		return
	}
	a.count++
	a.sumUsed += w.UsedPercent
	if a.windowSeconds == 0 && w.WindowSeconds > 0 {
		a.windowSeconds = w.WindowSeconds
	}
	if w.ResetAt <= 0 {
		return
	}
	if a.earliestAnyReset == 0 || w.ResetAt < a.earliestAnyReset {
		a.earliestAnyReset = w.ResetAt
	}
	if w.ResetAt > now.Unix() {
		if a.earliestFutureReset == 0 || w.ResetAt < a.earliestFutureReset {
			a.earliestFutureReset = w.ResetAt
		}
		if w.UsedPercent > 0 && (a.earliestActiveReset == 0 || w.ResetAt < a.earliestActiveReset) {
			a.earliestActiveReset = w.ResetAt
		}
	}
}

func (a *windowAccumulator) result() *poolQuotaWindow {
	if a.count == 0 {
		return nil
	}
	used := clampPercent(a.sumUsed / float64(a.count))
	resetAt := a.earliestActiveReset
	if resetAt == 0 {
		resetAt = a.earliestFutureReset
	}
	if resetAt == 0 {
		resetAt = a.earliestAnyReset
	}
	return &poolQuotaWindow{
		UsedPercent:       round2(used),
		RemainingPercent:  round2(100 - used),
		WindowSeconds:     a.windowSeconds,
		ResetAt:           resetAt,
		AccountsReporting: a.count,
	}
}

type codexCreditsAccumulator struct {
	present    bool
	hasCredits bool
	unlimited  bool
	remaining  float64
}

func (a *codexCreditsAccumulator) add(c *poolCodexCredits) {
	if c == nil {
		return
	}
	a.present = true
	if c.HasCredits {
		a.hasCredits = true
	}
	if c.Unlimited {
		a.unlimited = true
	}
	a.remaining += c.Remaining
}

func (a *codexCreditsAccumulator) result() *poolCodexCredits {
	if !a.present {
		return nil
	}
	return &poolCodexCredits{
		HasCredits: a.hasCredits,
		Unlimited:  a.unlimited,
		Remaining:  round2(a.remaining),
		Unit:       "credits",
	}
}

type copilotCreditsAccumulator struct {
	count         int
	used          float64
	entitlement   float64
	remaining     float64
	unlimited     bool
	earliestReset int64
}

func (a *copilotCreditsAccumulator) add(c *poolCopilotCredits, now time.Time) {
	if c == nil {
		return
	}
	a.count++
	a.used += c.Used
	a.entitlement += c.Entitlement
	a.remaining += c.Remaining
	if c.Unlimited {
		a.unlimited = true
	}
	if c.ResetAt > now.Unix() && (a.earliestReset == 0 || c.ResetAt < a.earliestReset) {
		a.earliestReset = c.ResetAt
	}
}

func (a *copilotCreditsAccumulator) result() *poolCopilotCredits {
	if a.count == 0 {
		return nil
	}
	remainingPct := 0.0
	if a.unlimited {
		remainingPct = 100
	} else if a.entitlement > 0 {
		remainingPct = clampPercent((a.remaining / a.entitlement) * 100)
	}
	return &poolCopilotCredits{
		Used:             round2(a.used),
		Entitlement:      round2(a.entitlement),
		Remaining:        round2(a.remaining),
		RemainingPercent: round2(remainingPct),
		Unlimited:        a.unlimited,
		ResetAt:          a.earliestReset,
	}
}

type openAIAPICreditsAccumulator struct {
	count           int
	granted         float64
	used            float64
	remaining       float64
	paidAvailable   float64
	earliestExpires int64
	estimated       bool
}

func (a *openAIAPICreditsAccumulator) add(c *poolOpenAIAPICredits, now time.Time) {
	if c == nil {
		return
	}
	a.count++
	a.granted += c.GrantedUSD
	a.used += c.UsedUSD
	a.remaining += c.RemainingUSD
	a.paidAvailable += c.PaidAvailableUSD
	if c.Estimated {
		a.estimated = true
	}
	if c.ExpiresAt > now.Unix() && (a.earliestExpires == 0 || c.ExpiresAt < a.earliestExpires) {
		a.earliestExpires = c.ExpiresAt
	}
}

func (a *openAIAPICreditsAccumulator) result() *poolOpenAIAPICredits {
	if a.count == 0 {
		return nil
	}
	return &poolOpenAIAPICredits{
		GrantedUSD:       round2(a.granted),
		UsedUSD:          round2(a.used),
		RemainingUSD:     round2(a.remaining),
		PaidAvailableUSD: round2(a.paidAvailable),
		ExpiresAt:        a.earliestExpires,
		Estimated:        a.estimated,
	}
}

func clampPercent(value float64) float64 {
	return math.Max(0, math.Min(100, value))
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
