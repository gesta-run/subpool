# Subpool Usage Source for Paseo

Reads your `[model_providers.subpool]` configuration from `~/.codex/config.toml` (or `SUBPOOL_API_BASE` + `SUBPOOL_API_KEY` environment variables) and fetches read-only pool quota and API key token totals from `GET /v1/subpool/quota`.

## Install in Paseo

From GitHub:

```bash
paseo plugin add git:gesta-run/subpool:integrations/paseo/subpool-usage-source
```

Or from a local checkout:

```bash
paseo plugin add ./integrations/paseo/subpool-usage-source
```

If you previously signed into a direct ChatGPT account in `~/.codex/auth.json` that you no longer use, back up or remove that file so Paseo's built-in Codex usage source does not keep showing stale direct-account limits.

## Using with T3 Code (no plugin needed)

In T3 Code **Settings → Usage Limit Sources**, add an **HTTP** source:

- **URL**: `https://<your-subpool-host>/v1/subpool/quota?format=http-quota`
- **Token**: your Subpool employee API key
