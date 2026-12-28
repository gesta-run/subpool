package codex

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// PlanLabel names a ChatGPT plan with its monthly US list price. Plans without
// a single fixed price keep the upstream name.
func PlanLabel(planType string) string {
	planType = strings.TrimSpace(planType)
	switch strings.ToLower(planType) {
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

type UsageWindow struct {
	UsedPercent      float64 `json:"used_percent"`
	RemainingPercent float64 `json:"remaining_percent"`
	WindowSeconds    int64   `json:"window_seconds"`
	ResetAt          int64   `json:"reset_at"`
}

type CreditsSnapshot struct {
	HasCredits bool    `json:"has_credits"`
	Unlimited  bool    `json:"unlimited"`
	Balance    *string `json:"balance"`
}

type UsageSnapshot struct {
	PlanType     string           `json:"plan_type,omitempty"`
	UsageAllowed *bool            `json:"usage_allowed,omitempty"`
	LimitReason  string           `json:"limit_reason,omitempty"`
	FiveHour     *UsageWindow     `json:"five_hour,omitempty"`
	Weekly       *UsageWindow     `json:"weekly,omitempty"`
	Credits      *CreditsSnapshot `json:"credits,omitempty"`
}

func (s *UsageSnapshot) markUsageBlocked(reason string) {
	allowed := false
	s.UsageAllowed = &allowed
	s.LimitReason = reason
}

func (s UsageSnapshot) AllowsUsageAt(now time.Time) bool {
	if s.UsageAllowed != nil && !*s.UsageAllowed {
		return false
	}
	return (!usageWindowBlocked(s.FiveHour, now) && !usageWindowBlocked(s.Weekly, now)) || s.Credits.PrepaidBalance() > 0
}

// PrepaidBalance only accepts a finite, positive balance explicitly reported as
// available. An unlimited entitlement is not evidence of prepaid credits.
func (c *CreditsSnapshot) PrepaidBalance() float64 {
	if c == nil || !c.HasCredits || c.Unlimited || c.Balance == nil {
		return 0
	}
	balance, err := strconv.ParseFloat(*c.Balance, 64)
	if err != nil || balance <= 0 || math.IsNaN(balance) || math.IsInf(balance, 0) {
		return 0
	}
	return balance
}

func usageWindowBlocked(window *UsageWindow, now time.Time) bool {
	if window == nil || window.UsedPercent < 100 {
		return false
	}
	return window.ResetAt <= 0 || now.Unix() < window.ResetAt
}

func normalizeUsageWindow(usedPercent float64, windowSeconds, resetAt int64) *UsageWindow {
	used := math.Max(0, math.Min(100, usedPercent))
	return &UsageWindow{UsedPercent: used, RemainingPercent: 100 - used, WindowSeconds: windowSeconds, ResetAt: resetAt}
}
