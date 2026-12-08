CREATE TABLE provider_overload_windows (
    provider_account_id uuid PRIMARY KEY REFERENCES provider_accounts(id) ON DELETE CASCADE,
    failures timestamptz[] NOT NULL
);

ALTER TABLE provider_accounts ADD COLUMN overload_cooldown_until timestamptz;
