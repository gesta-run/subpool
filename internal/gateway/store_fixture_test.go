package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/store"
)

type fakeStore struct {
	store.Store
	quotaCalls              int
	quotaPreferred          domain.ProviderAccount
	settingsMu              sync.RWMutex
	settings                domain.Settings
	settingsErr             error
	route                   domain.KeyRoute
	sessionAccount          domain.ProviderAccount
	sessionErr              error
	reassigned              domain.ProviderAccount
	reassignedAccounts      []domain.ProviderAccount
	poolAccounts            []domain.ProviderAccount
	quotaAccounts           []domain.ProviderAccount
	quotaAccountsErr        error
	companyAccounts         []domain.ProviderAccount
	companyAccountsErr      error
	usageTotalsTotal        domain.UsageTotals
	usageTotalsToday        domain.UsageTotals
	usageTotalsErr          error
	resolveErr              error
	reassignExcludes        [][]string
	usageInput, usageOutput int64
	sessionSaved            bool
	savedAccount            string
	status                  []string
	cooldownUntil           *time.Time
	usageFailures           int
	sessionFailures         int
	usageCalls              int
	sessionCalls            int
	allowCalls              int
	usageCommitUncertain    bool
	usageEvents             map[string]struct{}
	requestEvents           map[string]string
	healthFailureCodes      []string
	overloadAccounts        []string
	availabilityUpdates     []providerAvailabilityUpdate
	sessionSavedSignal      chan struct{}
}

func (f *fakeStore) RecordProviderOverload(_ context.Context, accountID string, _ time.Time) (*time.Time, error) {
	f.settingsMu.Lock()
	defer f.settingsMu.Unlock()
	f.overloadAccounts = append(f.overloadAccounts, accountID)
	return nil, nil
}

func (f *fakeStore) GetSettings(context.Context) (domain.Settings, error) {
	f.settingsMu.RLock()
	defer f.settingsMu.RUnlock()
	return f.settings, f.settingsErr
}

func (f *fakeStore) setSettings(settings domain.Settings) {
	f.settingsMu.Lock()
	defer f.settingsMu.Unlock()
	f.settings = settings
}
