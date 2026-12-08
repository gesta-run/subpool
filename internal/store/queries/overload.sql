-- name: LockProviderOverloadAccount :one
SELECT status, cooldown_until, overload_cooldown_until
FROM provider_accounts
WHERE id = sqlc.arg(provider_account_id)
FOR UPDATE;

-- name: RecordProviderOverloadFailure :one
INSERT INTO provider_overload_windows(provider_account_id, failures)
VALUES (sqlc.arg(provider_account_id), ARRAY[sqlc.arg(now)::timestamptz])
ON CONFLICT (provider_account_id) DO UPDATE
SET failures = ARRAY(
    SELECT failure FROM unnest(provider_overload_windows.failures) AS failure
    WHERE failure > sqlc.arg(window_start)::timestamptz
) || ARRAY[sqlc.arg(now)::timestamptz]
RETURNING cardinality(failures)::integer AS failure_count;

-- name: ClearProviderOverloadFailures :exec
DELETE FROM provider_overload_windows
WHERE provider_account_id = sqlc.arg(provider_account_id);

-- name: SetProviderOverloadCooldown :exec
UPDATE provider_accounts
SET overload_cooldown_until = sqlc.arg(cooldown_until)
WHERE id = sqlc.arg(provider_account_id);
