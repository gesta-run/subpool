import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { discover, fetchUsage, parseCodexSubpoolConfig } from "./usage.ts";

test("parseCodexSubpoolConfig extracts subpool base_url and bearer token", () => {
  const toml = `
model = "gpt-5.6-sol"
model_provider = "subpool" # active provider

[model_providers.subpool]
name = "Subpool"
base_url = "http://3.21.189.90:8082/v1/"
wire_api = "responses"
experimental_bearer_token = "sk-test-token-123"
requires_openai_auth = false
`;
  const parsed = parseCodexSubpoolConfig(toml);
  assert.deepEqual(parsed, {
    baseUrl: "http://3.21.189.90:8082/v1",
    token: "sk-test-token-123",
    providerKey: "subpool",
    displayName: "Subpool",
  });
});

test("discover and fetchUsage map subpool quota response into Paseo UsageReport", async () => {
  const dir = await mkdtemp(join(tmpdir(), "subpool-plugin-test-"));
  try {
    const codexDir = join(dir, ".codex");
    await writeFile(
      join(dir, "config.toml"),
      `
model_provider = "subpool"

[model_providers.subpool]
name = "Subpool"
base_url = "https://subpool.example.com/v1"
experimental_bearer_token = "sk-emp-secret"
`,
      "utf8",
    );

    const accounts = await discover(
      { kind: "global" },
      { home: dir, env: { HOME: dir, CODEX_HOME: dir } },
    );
    assert.equal(accounts.length, 1);
    assert.equal(accounts[0].label, "Subpool (subpool.example.com)");

    const mockFetch: typeof fetch = async (url, init) => {
      assert.equal(url, "https://subpool.example.com/v1/subpool/quota");
      assert.equal(
        (init?.headers as Record<string, string>)?.Authorization,
        "Bearer sk-emp-secret",
      );
      return new Response(
        JSON.stringify({
          object: "subpool.quota",
          checked_at: "2026-12-22T10:00:00Z",
          pool: {
            id: "pool-1",
            name: "Codex Team",
            provider: "codex",
            accounts_total: 2,
            accounts_available: 1,
            accounts_with_quota: 2,
          },
          api_key: {
            id: "key-1",
            key_hint: "sk-...1234",
            rate_limit: 60,
            usage: {
              today: { input_tokens: 1500, output_tokens: 500 },
              total: { input_tokens: 2500000, output_tokens: 300000 },
            },
          },
          quota: {
            plan_types: ["pro"],
            usage_allowed: true,
            five_hour: {
              used_percent: 60,
              remaining_percent: 40,
              window_seconds: 18000,
              reset_at: 1797942000,
              accounts_reporting: 2,
            },
            weekly: {
              used_percent: 35,
              remaining_percent: 65,
              window_seconds: 604800,
              reset_at: 1798440000,
              accounts_reporting: 2,
            },
            credits: {
              has_credits: true,
              unlimited: false,
              remaining: 12.5,
              unit: "credits",
            },
          },
          assigned_account: {
            provider: "codex",
            status: "active",
            health_status: "healthy",
            available: true,
            plan_type: "pro",
            stale: false,
            five_hour: {
              used_percent: 20,
              remaining_percent: 80,
              window_seconds: 18000,
              reset_at: 1797942000,
            },
            weekly: {
              used_percent: 15,
              remaining_percent: 85,
              window_seconds: 604800,
              reset_at: 1798440000,
            },
          },
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    };

    const report = await fetchUsage(accounts[0].input, mockFetch, {
      home: dir,
      env: { HOME: dir, CODEX_HOME: dir },
    });
    assert.equal(report.status, "available");
    assert.equal(report.planLabel, "Codex Team · pro");
    assert.equal(report.windows?.length, 4);
    assert.equal(report.balances?.length, 1);
    assert.equal(report.balances?.[0].remaining, 12.5);
    assert.equal(report.details?.length, 3);
    assert.match(report.details?.[0].value ?? "", /1\/2 available/);
    void codexDir;
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
