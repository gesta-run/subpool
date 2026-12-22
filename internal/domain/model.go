package domain

import (
	"encoding/json"
	"time"
)

const (
	ProviderCodex            = "codex"
	ProviderCopilot          = "copilot"
	ProviderAntigravity      = "antigravity"
	ProviderOpenAICompatible = "openai_compatible"
	ProviderMixed            = "mixed"
	CredentialSubscription   = "subscription_oauth"
	CredentialAPIKey         = "api_key"
	AccountActive            = "active"
	AccountCoolingDown       = "cooling_down"
	AccountExhausted         = "exhausted"
	AccountAuthFailed        = "auth_failed"
	AccountDisabled          = "disabled"
	HealthUnknown            = "unknown"
	HealthHealthy            = "healthy"
	HealthUnhealthy          = "unhealthy"
)

type ProviderAccount struct {
	ID                       string          `json:"id"`
	Provider                 string          `json:"provider"`
	CredentialType           string          `json:"credential_type"`
	DisplayName              string          `json:"display_name"`
	Email                    string          `json:"email,omitempty"`
	SubjectHMAC              []byte          `json:"-"`
	CredentialCiphertext     []byte          `json:"-"`
	CredentialVersion        int             `json:"credential_version"`
	Status                   string          `json:"status"`
	FastModeEnabled          bool            `json:"fast_mode_enabled"`
	HealthStatus             string          `json:"health_status"`
	LastHealthErrorCode      string          `json:"last_health_error_code,omitempty"`
	ConsecutiveFailures      int             `json:"consecutive_health_failures"`
	LastCheckedAt            *time.Time      `json:"last_checked_at,omitempty"`
	NextHealthCheckAt        *time.Time      `json:"next_health_check_at,omitempty"`
	AssignedAPIKeys          int             `json:"assigned_api_keys"`
	QuotaProvider            string          `json:"quota_provider,omitempty"`
	QuotaAuthorized          bool            `json:"quota_authorized,omitempty"`
	QuotaAuthorizationMethod string          `json:"quota_authorization_method,omitempty"`
	QuotaAccessKeyIDHint     string          `json:"quota_access_key_id_hint,omitempty"`
	QuotaSnapshot            json.RawMessage `json:"quota_snapshot"`
	QuotaCheckedAt           *time.Time      `json:"quota_checked_at,omitempty"`
	LastQuotaErrorCode       string          `json:"last_quota_error_code,omitempty"`
	CooldownUntil            *time.Time      `json:"cooldown_until,omitempty"`
	LastSuccessAt            *time.Time      `json:"last_success_at,omitempty"`
	LastFailureAt            *time.Time      `json:"last_failure_at,omitempty"`
	CreatedAt                time.Time       `json:"created_at"`
	UpdatedAt                time.Time       `json:"updated_at"`
}

type ProviderAccountUpdate struct {
	DisplayName     *string `json:"display_name,omitempty"`
	Status          *string `json:"status,omitempty"`
	FastModeEnabled *bool   `json:"fast_mode_enabled,omitempty"`
}

type ProviderModel struct {
	ID               string   `json:"id"`
	DisplayName      string   `json:"display_name,omitempty"`
	Description      string   `json:"description,omitempty"`
	IsDefault        bool     `json:"is_default,omitempty"`
	ReasoningEfforts []string `json:"reasoning_efforts,omitempty"`
	InputModalities  []string `json:"input_modalities,omitempty"`
}

type Settings struct {
	MaxAPIKeysPerAccount        int       `json:"max_api_keys_per_account"`
	MaxRequestBodyBytes         int64     `json:"max_request_body_bytes"`
	MaxInflightRequestBodyBytes int64     `json:"max_inflight_request_body_bytes"`
	UpdatedAt                   time.Time `json:"updated_at"`

	DefaultModel DefaultModel `json:"default_model"`
}

type Pool struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Provider    string           `json:"provider"`
	Accounts    []PoolAccount    `json:"accounts,omitempty"`
	ChatCredits *ChatCreditRoute `json:"chat_credits,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

type PoolAccount struct {
	PoolID            string `json:"pool_id"`
	ProviderAccountID string `json:"provider_account_id"`
	Weight            int    `json:"weight"`
	Priority          int    `json:"priority"`
	Enabled           bool   `json:"enabled"`
}

// ScopeOpenAIPromotionalChat permits Chat Completions only through a promotional grant.
const ScopeOpenAIPromotionalChat = "openai_promotional_chat"

// ScopeOpenAIPromotionalResponses permits only stateless Responses with local function tools.
const ScopeOpenAIPromotionalResponses = "openai_promotional_responses"

type APIKey struct {
	ID                string     `json:"id"`
	PoolID            string     `json:"pool_id"`
	ProviderAccountID string     `json:"provider_account_id"`
	EmployeeID        string     `json:"employee_id"`
	EmployeeName      string     `json:"employee_name"`
	KeyHMAC           []byte     `json:"-"`
	KeyHint           string     `json:"key_hint"`
	Scopes            []string   `json:"scopes"`
	RateLimit         int        `json:"rate_limit"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`

	// DefaultModel is the key's own override. An empty model follows the global default.
	DefaultModel DefaultModel `json:"default_model"`
}

type KeyRoute struct {
	Key               APIKey
	Pool              Pool
	Account           ProviderAccount
	MembershipEnabled bool
	// DefaultModel is the effective choice after applying the key's override.
	DefaultModel DefaultModel
}

type UsageSummary struct {
	APIKeyID     string `json:"api_key_id"`
	EmployeeName string `json:"employee_name"`
	KeyHint      string `json:"key_hint"`
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type UsageEmployeeSummary struct {
	EmployeeID   string `json:"employee_id"`
	EmployeeName string `json:"employee_name"`
	KeyCount     int64  `json:"key_count"`
	ModelCount   int64  `json:"model_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type UsageKeySummary struct {
	APIKeyID     string `json:"api_key_id"`
	EmployeeName string `json:"employee_name"`
	KeyHint      string `json:"key_hint"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type UsageTotals struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

type UsageSummaryFilter struct {
	APIKeyID   string
	From       *time.Time
	To         *time.Time
	AfterTotal *int64
	AfterID    string
	AfterModel string
	Limit      int
}

type AuditEvent struct {
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Result     string
}
