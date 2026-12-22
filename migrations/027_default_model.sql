-- Clients that send model "default" use these values. An empty model on a key
-- follows the global default; an empty global model means it is not configured.
ALTER TABLE global_settings
    ADD COLUMN default_model text NOT NULL DEFAULT '',
    ADD COLUMN default_reasoning_effort text NOT NULL DEFAULT '',
    ADD CONSTRAINT global_settings_default_model_pair CHECK ((default_model = '') = (default_reasoning_effort = ''));

ALTER TABLE api_keys
    ADD COLUMN default_model text NOT NULL DEFAULT '',
    ADD COLUMN default_reasoning_effort text NOT NULL DEFAULT '',
    ADD CONSTRAINT api_keys_default_model_pair CHECK ((default_model = '') = (default_reasoning_effort = ''));
