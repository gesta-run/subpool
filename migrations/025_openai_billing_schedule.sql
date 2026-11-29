ALTER TABLE provider_accounts
    ADD COLUMN openai_billing_slot_at timestamptz,
    ADD COLUMN openai_billing_retry_at timestamptz;
