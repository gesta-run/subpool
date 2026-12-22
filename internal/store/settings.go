package store

import (
	"context"
	"fmt"

	"github.com/gesta-run/subpool/internal/domain"
	"github.com/gesta-run/subpool/internal/store/storedb"
)

// PatchSettings serializes partial updates across all instances sharing the database.
func (p *Postgres) PatchSettings(ctx context.Context, update domain.SettingsUpdate, defaults domain.Settings) (domain.Settings, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return domain.Settings{}, wrapDB("begin settings update", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := p.queries.WithTx(tx)
	row, err := queries.GetSettingsForUpdate(ctx)
	if err != nil {
		return domain.Settings{}, wrapDB("lock settings", err)
	}
	settings, err := update.Apply(domain.Settings{
		MaxAPIKeysPerAccount: int(row.MaxApiKeysPerAccount), MaxRequestBodyBytes: row.MaxRequestBodyBytes,
		MaxInflightRequestBodyBytes: row.MaxInflightRequestBodyBytes, UpdatedAt: row.UpdatedAt.Time,
	}, defaults)
	if err != nil {
		return domain.Settings{}, fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	affected, err := queries.UpdateSettings(ctx, storedb.UpdateSettingsParams{
		MaxApiKeysPerAccount: int32(settings.MaxAPIKeysPerAccount), MaxRequestBodyBytes: settings.MaxRequestBodyBytes,
		MaxInflightRequestBodyBytes: settings.MaxInflightRequestBodyBytes,
	})
	if err := wrapMutation("update settings", affected, err); err != nil {
		return domain.Settings{}, err
	}
	updated, err := queries.GetSettings(ctx)
	if err != nil {
		return domain.Settings{}, wrapDB("read updated settings", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Settings{}, wrapDB("commit settings update", err)
	}
	return settingsFromRow(updated), nil
}

func settingsFromRow(row storedb.GetSettingsRow) domain.Settings {
	return domain.Settings{
		MaxAPIKeysPerAccount: int(row.MaxApiKeysPerAccount), MaxRequestBodyBytes: row.MaxRequestBodyBytes,
		MaxInflightRequestBodyBytes: row.MaxInflightRequestBodyBytes, UpdatedAt: row.UpdatedAt.Time,
		DefaultModel: domain.DefaultModel{Model: row.DefaultModel, ReasoningEffort: row.DefaultReasoningEffort},
	}
}

func (p *Postgres) SetDefaultModel(ctx context.Context, choice domain.DefaultModel) error {
	affected, err := p.queries.SetDefaultModel(ctx, storedb.SetDefaultModelParams{
		Model: choice.Model, ReasoningEffort: choice.ReasoningEffort,
	})
	return wrapMutation("set default model", affected, err)
}

// SetAPIKeyDefaultModel stores a key's override. An empty choice follows the global default.
func (p *Postgres) SetAPIKeyDefaultModel(ctx context.Context, id string, choice domain.DefaultModel) error {
	affected, err := p.queries.SetAPIKeyDefaultModel(ctx, storedb.SetAPIKeyDefaultModelParams{
		Model: choice.Model, ReasoningEffort: choice.ReasoningEffort, ID: id,
	})
	return wrapMutation("set API key default model", affected, err)
}
