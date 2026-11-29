package health

import (
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gesta-run/subpool/internal/credential"
	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/provider/bailian"
	"github.com/gesta-run/subpool/internal/provider/codex"
	"github.com/gesta-run/subpool/internal/provider/copilot"
	"github.com/gesta-run/subpool/internal/provider/openaicompat"
	"github.com/gesta-run/subpool/internal/store"
)

const (
	checkInterval = 5 * time.Minute
	checkTimeout  = 5 * time.Second
	// CheckTimeout includes the model probe and independent quota authorization and usage requests.
	CheckTimeout = 15 * time.Second
)

type Cipher interface {
	Decrypt([]byte) ([]byte, error)
}

type CodexUsage interface {
	Usage(context.Context, codex.Credentials) (codex.UsageSnapshot, error)
}

type CompatibleModels interface {
	Models(context.Context, openaicompat.Credentials) (*http.Response, error)
}

type CopilotCredits interface {
	Credits(context.Context, copilot.Credentials) (copilot.CreditsSnapshot, error)
}

type Result struct {
	HealthStatus     string
	ErrorCode        string
	QuotaErrorCode   string
	Email            string
	QuotaSnapshot    json.RawMessage
	costsBehind      *costsBehindBalance
	UsageAllowed     *bool
	AuthFailed       bool
	Failure          bool
	QuotaProbeFailed bool
	QuotaSkipped     bool
}

type Checker struct {
	store         store.Store
	cipher        Cipher
	codex         CodexUsage
	compatible    CompatibleModels
	copilot       CopilotCredits
	bailian       BailianUsage
	openaiBalance OpenAIBalance
	antigravity   AntigravityModels
	refresher     credential.AccountRefresher
	now           func() time.Time

	billingMu            sync.Mutex
	billingInFlight      bool
	nextBillingRequestAt time.Time
}

func NewChecker(st store.Store, cipher Cipher, codexUsage CodexUsage, compatible CompatibleModels, copilotCredits ...CopilotCredits) *Checker {
	checker := &Checker{store: st, cipher: cipher, codex: codexUsage, compatible: compatible, bailian: bailian.NewClient(nil), now: time.Now}
	if len(copilotCredits) > 0 {
		checker.copilot = copilotCredits[0]
	}
	return checker
}

func (c *Checker) Check(ctx context.Context, account domain.ProviderAccount) Result {
	return c.check(ctx, account, false)
}

func (c *Checker) check(ctx context.Context, account domain.ProviderAccount, forceBilling bool) Result {
	timeout := checkTimeout
	if account.Provider == domain.ProviderOpenAICompatible {
		timeout = CheckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	plaintext, err := c.cipher.Decrypt(account.CredentialCiphertext)
	if err != nil {
		result := Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "credential_unavailable", Failure: true}
		if account.Provider == domain.ProviderCodex {
			result.QuotaErrorCode = result.ErrorCode
		}
		return result
	}
	switch account.Provider {
	case domain.ProviderCodex:
		var credentials codex.Credentials
		if json.Unmarshal(plaintext, &credentials) != nil {
			return Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "credential_unavailable", QuotaErrorCode: "credential_unavailable", Failure: true}
		}
		snapshot, usageErr := c.codex.Usage(ctx, credentials)
		err = usageErr
		if err == nil {
			raw, marshalErr := json.Marshal(snapshot)
			if marshalErr != nil {
				return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "invalid_usage_response", QuotaErrorCode: "invalid_usage_response", Failure: true}
			}
			return Result{HealthStatus: domain.HealthHealthy, Email: credentials.Email, QuotaSnapshot: raw, UsageAllowed: snapshot.UsageAllowed}
		}
		return classifyCodexQuotaError(err)
	case domain.ProviderOpenAICompatible:
		return c.checkCompatible(ctx, plaintext, account, forceBilling)
	case domain.ProviderAntigravity:
		return c.checkAntigravity(ctx, account, plaintext)
	case domain.ProviderCopilot:
		var credentials copilot.Credentials
		if json.Unmarshal(plaintext, &credentials) != nil || c.copilot == nil {
			return Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "credential_unavailable", Failure: true}
		}
		snapshot, creditsErr := c.copilot.Credits(ctx, credentials)
		if creditsErr != nil {
			return classifyCopilotQuotaError(creditsErr)
		}
		raw, marshalErr := json.Marshal(snapshot)
		if marshalErr != nil {
			return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "invalid_usage_response", QuotaErrorCode: "invalid_usage_response", Failure: true}
		}
		return Result{
			HealthStatus: domain.HealthHealthy, Email: credentials.Email, QuotaSnapshot: raw, UsageAllowed: snapshot.UsageAllowed,
		}
	default:
		return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "probe_unsupported"}
	}
}

func (c *Checker) ApplyNewAccount(account *domain.ProviderAccount, result Result) {
	now := c.now()
	next := c.nextCheck(account.ID, now)
	if result.QuotaProbeFailed {
		account.HealthStatus = domain.HealthUnknown
		account.LastQuotaErrorCode = result.QuotaErrorCode
		account.NextHealthCheckAt = &next
		return
	}
	account.HealthStatus = result.HealthStatus
	account.Email = result.Email
	account.QuotaSnapshot = result.QuotaSnapshot
	if len(result.QuotaSnapshot) > 0 {
		account.QuotaCheckedAt = &now
		account.LastQuotaErrorCode = ""
	} else if result.QuotaErrorCode != "" {
		account.LastQuotaErrorCode = result.QuotaErrorCode
	}
	account.LastHealthErrorCode = result.ErrorCode
	account.LastCheckedAt = &now
	account.NextHealthCheckAt = &next
	if result.UsageAllowed != nil && !*result.UsageAllowed && account.Status != domain.AccountDisabled && account.Status != domain.AccountAuthFailed {
		account.Status = domain.AccountExhausted
	}
	if result.Failure {
		account.ConsecutiveFailures = 1
	}
}

func (c *Checker) CheckAccount(ctx context.Context, accountID string) (domain.ProviderAccount, error) {
	if _, err := c.store.ReactivateProviderIfCooldownExpired(ctx, accountID, c.now()); err != nil {
		return domain.ProviderAccount{}, err
	}
	account, err := c.store.GetProviderAccount(ctx, accountID)
	if err != nil {
		return domain.ProviderAccount{}, err
	}
	result := c.check(ctx, account, true)
	persistCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err = c.persist(persistCtx, account.ID, result); err != nil {
		return domain.ProviderAccount{}, err
	}
	return c.store.GetProviderAccount(persistCtx, account.ID)
}

func (c *Checker) Run(ctx context.Context) {
	c.runBatch(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.runBatch(ctx)
		}
	}
}

func (c *Checker) runBatch(ctx context.Context) {
	now := c.now()
	accounts, err := c.store.ClaimProviderHealthChecks(ctx, 50, now, now.Add(2*time.Minute))
	if err != nil {
		slog.Error("provider health claim failed", "error", err)
		return
	}
	if len(accounts) > 0 {
		slog.Info("provider health batch claimed", "accounts", len(accounts))
	}
	semaphore := make(chan struct{}, 8)
	var wait sync.WaitGroup
	for _, account := range accounts {
		account := account
		wait.Add(1)
		go func() {
			defer wait.Done()
			select {
			case semaphore <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-semaphore }()
			if account.Status == domain.AccountCoolingDown {
				reactivated, reactivateErr := c.store.ReactivateProviderIfCooldownExpired(ctx, account.ID, now)
				if reactivateErr != nil {
					slog.Error("provider cooldown recovery failed", "account_id", account.ID, "error", reactivateErr)
					return
				}
				if !reactivated {
					return
				}
				account.Status = domain.AccountActive
				account.CooldownUntil = nil
			}
			checkCtx, cancel := context.WithTimeout(ctx, CheckTimeout)
			if account.Provider == domain.ProviderOpenAICompatible {
				// Claimed rows omit quota fields. Load the saved snapshot before
				// deciding whether the independent billing read is due.
				fresh, err := c.store.GetProviderAccount(checkCtx, account.ID)
				if err != nil {
					cancel()
					slog.Error("provider health snapshot read failed", "account_id", account.ID, "error", err)
					return
				}
				account = fresh
			}
			result := c.Check(checkCtx, account)
			cancel()
			persistCtx, persistCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer persistCancel()
			if persistErr := c.persist(persistCtx, account.ID, result); persistErr != nil && !errors.Is(persistErr, context.Canceled) {
				slog.Error("provider health update failed", "account_id", account.ID, "error", persistErr)
			}
		}()
	}
	wait.Wait()
}

func (c *Checker) persist(ctx context.Context, accountID string, result Result) error {
	now := c.now()
	next := c.nextCheck(accountID, now)
	if result.QuotaErrorCode != "" {
		slog.Warn("provider quota check failed", "account_id", accountID, "error_code", result.QuotaErrorCode)
	}
	if result.QuotaProbeFailed {
		return c.store.SetProviderQuotaError(ctx, accountID, result.QuotaErrorCode, next)
	}
	var err error
	if result.AuthFailed {
		err = c.store.UpdateProviderStatus(ctx, accountID, domain.AccountAuthFailed, nil)
	} else if result.Failure {
		err = c.store.RecordProviderHealthFailure(ctx, accountID, result.ErrorCode, now, next)
	} else {
		if result.UsageAllowed != nil {
			if err = c.store.SetProviderUsageAllowed(ctx, accountID, *result.UsageAllowed); err != nil {
				return err
			}
		}
		err = c.store.SetProviderHealth(ctx, accountID, result.HealthStatus, result.ErrorCode, now, next)
	}
	if err != nil {
		return err
	}
	if result.QuotaSkipped {
		return nil
	}
	if behind := result.costsBehind; behind != nil {
		return c.store.MarkOpenAICostsBehind(ctx, accountID, behind.credentialVersion, behind.checkedAt, now)
	}
	if result.Email != "" || len(result.QuotaSnapshot) > 0 {
		return c.store.UpdateProviderDetails(ctx, accountID, result.Email, result.QuotaSnapshot, now)
	}
	if result.QuotaErrorCode != "" {
		return c.store.SetProviderQuotaError(ctx, accountID, result.QuotaErrorCode, next)
	}
	return nil
}

func (c *Checker) nextCheck(accountID string, now time.Time) time.Time {
	jitter := time.Duration(crc32.ChecksumIEEE([]byte(accountID))%60) * time.Second
	return now.Add(checkInterval + jitter)
}

func classifyError(err error) Result {
	if copilot.IsDefinitiveAuthError(err) {
		return Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "authentication_failed", AuthFailed: true}
	}
	message := strings.ToLower(err.Error())
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(message, "timeout") {
		return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "timeout", Failure: true}
	}
	if strings.Contains(message, "status 401") || strings.Contains(message, "status 403") {
		return Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "authentication_failed", AuthFailed: true}
	}
	if strings.Contains(message, "status 429") {
		return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "quota_probe_rate_limited"}
	}
	return Result{HealthStatus: domain.HealthUnknown, ErrorCode: "connection_failed", Failure: true}
}

func classifyCodexQuotaError(err error) Result {
	result := classifyError(err)
	result.QuotaErrorCode = result.ErrorCode
	if result.AuthFailed {
		return result
	}
	result.ErrorCode = ""
	result.Failure = false
	result.QuotaProbeFailed = true
	return result
}

func classifyCopilotQuotaError(err error) Result {
	if errors.Is(err, copilot.ErrCredentialsIncomplete) {
		return Result{HealthStatus: domain.HealthUnhealthy, ErrorCode: "credential_unavailable", Failure: true}
	}
	result := classifyError(err)
	result.QuotaErrorCode = result.ErrorCode
	if result.AuthFailed {
		return result
	}
	result.ErrorCode = ""
	result.Failure = false
	result.QuotaProbeFailed = true
	return result
}
