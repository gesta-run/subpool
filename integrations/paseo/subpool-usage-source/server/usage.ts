import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import {
  balanceToneFromRemaining,
  hashAccountKey,
  toneFromUsedPct,
  unavailable,
  usedPctOf,
  windowFromReportedDuration,
  type UsageAccount,
  type UsageBalance,
  type UsageReport,
  type UsageScope,
  type UsageWindow,
} from "@getpaseo/plugin/server/usage";
import { z } from "zod";

export const inputSchema = z
  .object({
    source: z.enum(["codex_config", "env"]),
    configPath: z.string().min(1).optional(),
    providerKey: z.string().min(1).optional(),
  })
  .strict();

export type SubpoolUsageInput = z.infer<typeof inputSchema>;

export interface LookupOptions {
  home?: string;
  env?: NodeJS.ProcessEnv;
}

interface SubpoolEndpoint {
  baseUrl: string;
  token: string;
  providerKey: string;
  displayName?: string;
}

const windowSchema = z.object({
  used_percent: z.number().finite(),
  remaining_percent: z.number().finite().optional(),
  window_seconds: z.number().finite().optional(),
  reset_at: z.number().finite().optional(),
  accounts_reporting: z.number().int().optional(),
});

const codexCreditsSchema = z.object({
  has_credits: z.boolean(),
  unlimited: z.boolean(),
  remaining: z.number().finite(),
  unit: z.string().optional(),
});

const copilotCreditsSchema = z.object({
  used: z.number().finite(),
  entitlement: z.number().finite(),
  remaining: z.number().finite(),
  remaining_percent: z.number().finite(),
  unlimited: z.boolean(),
  reset_at: z.number().finite().optional(),
});

const openAICreditsSchema = z.object({
  granted_usd: z.number().finite(),
  used_usd: z.number().finite(),
  remaining_usd: z.number().finite(),
  paid_available_usd: z.number().finite().optional(),
  expires_at: z.number().finite().optional(),
  estimated: z.boolean().optional(),
});

const tokenTotalsSchema = z.object({
  input_tokens: z.number().int().nonnegative(),
  output_tokens: z.number().int().nonnegative(),
});

const quotaResponseSchema = z.object({
  object: z.literal("subpool.quota"),
  checked_at: z.string().optional(),
  pool: z.object({
    id: z.string(),
    name: z.string(),
    provider: z.string(),
    accounts_total: z.number().int(),
    accounts_available: z.number().int(),
    accounts_with_quota: z.number().int(),
  }),
  api_key: z.object({
    id: z.string(),
    key_hint: z.string().optional(),
    rate_limit: z.number().int().optional(),
    expires_at: z.string().nullish(),
    usage: z
      .object({
        today: tokenTotalsSchema,
        total: tokenTotalsSchema,
      })
      .optional(),
  }),
  quota: z.object({
    plan_types: z.array(z.string()).nullish(),
    usage_allowed: z.boolean(),
    five_hour: windowSchema.nullish(),
    weekly: windowSchema.nullish(),
    monthly: windowSchema.nullish(),
    credits: codexCreditsSchema.nullish(),
    copilot_credits: copilotCreditsSchema.nullish(),
    openai_api_credits: openAICreditsSchema.nullish(),
  }),
  assigned_account: z
    .object({
      provider: z.string(),
      status: z.string(),
      health_status: z.string(),
      available: z.boolean(),
      plan_type: z.string().optional(),
      stale: z.boolean().optional(),
      five_hour: windowSchema.nullish(),
      weekly: windowSchema.nullish(),
      monthly: windowSchema.nullish(),
    })
    .nullish(),
});

export function parseCodexSubpoolConfig(
  tomlText: string,
  env: NodeJS.ProcessEnv = process.env,
): SubpoolEndpoint | null {
  let topModelProvider: string | undefined;
  let currentSection = "";
  const providers = new Map<string, Record<string, string>>();

  for (const rawLine of tomlText.split(/\r?\n/)) {
    const line = stripTomlComment(rawLine).trim();
    if (!line) continue;

    const sectionMatch = line.match(/^\[(.+)\]$/);
    if (sectionMatch) {
      currentSection = sectionMatch[1].trim();
      continue;
    }

    const kvMatch = line.match(/^([A-Za-z0-9_.-]+)\s*=\s*(.+)$/);
    if (!kvMatch) continue;
    const key = kvMatch[1];
    const value = parseTomlString(kvMatch[2].trim());
    if (value === null) continue;

    if (!currentSection) {
      if (key === "model_provider") topModelProvider = value;
      continue;
    }

    const providerMatch = currentSection.match(/^model_providers\.([A-Za-z0-9_-]+|"[^"]+")$/);
    if (providerMatch) {
      const providerKey = providerMatch[1].replace(/^"|"$/g, "");
      const table = providers.get(providerKey) ?? {};
      table[key] = value;
      providers.set(providerKey, table);
    }
  }

  const candidateKeys = [
    ...(topModelProvider && topModelProvider.toLowerCase().includes("subpool")
      ? [topModelProvider]
      : []),
    "subpool",
    ...(topModelProvider ? [topModelProvider] : []),
  ];

  const visited = new Set<string>();
  for (const key of candidateKeys) {
    if (!key || visited.has(key)) continue;
    visited.add(key);
    const table = providers.get(key);
    if (!table) continue;
    const isSubpoolNamed =
      key.toLowerCase().includes("subpool") ||
      (table.name ?? "").toLowerCase().includes("subpool");
    if (!isSubpoolNamed) continue;

    const baseUrl = table.base_url?.trim();
    const token =
      table.experimental_bearer_token?.trim() ||
      (table.env_key ? env[table.env_key]?.trim() : undefined);
    if (baseUrl && token) {
      return {
        baseUrl: baseUrl.replace(/\/+$/, ""),
        token,
        providerKey: key,
        displayName: table.name?.trim() || key,
      };
    }
  }
  return null;
}

function stripTomlComment(line: string): string {
  let inDouble = false;
  let inSingle = false;
  let escaped = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (escaped) {
      escaped = false;
      continue;
    }
    if (inDouble && ch === "\\") {
      escaped = true;
      continue;
    }
    if (!inSingle && ch === '"') {
      inDouble = !inDouble;
      continue;
    }
    if (!inDouble && ch === "'") {
      inSingle = !inSingle;
      continue;
    }
    if (!inDouble && !inSingle && ch === "#") {
      return line.slice(0, i);
    }
  }
  return line;
}

function parseTomlString(raw: string): string | null {
  if (raw.startsWith('"') && raw.endsWith('"') && raw.length >= 2) {
    try {
      return JSON.parse(raw) as string;
    } catch {
      return raw.slice(1, -1);
    }
  }
  if (raw.startsWith("'") && raw.endsWith("'") && raw.length >= 2) {
    return raw.slice(1, -1);
  }
  return null;
}

async function readSubpoolEndpoint(
  input: SubpoolUsageInput,
  lookup: LookupOptions = {},
): Promise<SubpoolEndpoint | null> {
  const env = lookup.env ?? process.env;
  if (input.source === "env") {
    const baseUrl = env.SUBPOOL_API_BASE?.trim()?.replace(/\/+$/, "");
    const token = env.SUBPOOL_API_KEY?.trim();
    if (!baseUrl || !token) return null;
    return { baseUrl, token, providerKey: "subpool", displayName: "Subpool" };
  }
  if (!input.configPath) return null;
  try {
    const text = await readFile(input.configPath, "utf8");
    return parseCodexSubpoolConfig(text, env);
  } catch {
    return null;
  }
}

function codexConfigPaths(env: NodeJS.ProcessEnv, home: string): string[] {
  const paths = [
    ...(env.CODEX_HOME ? [join(env.CODEX_HOME, "config.toml")] : []),
    join(home, ".codex", "config.toml"),
  ];
  return [...new Set(paths)];
}

export async function discover(
  scope: UsageScope,
  lookup: LookupOptions = {},
): Promise<UsageAccount[]> {
  if (scope.kind === "session" && scope.provider !== "codex") return [];

  const baseEnv = scope.kind === "session" ? scope.env : (lookup.env ?? process.env);
  const env = scope.launch ? { ...baseEnv, ...scope.launch.env } : baseEnv;
  const home = env.HOME || env.USERPROFILE || lookup.home || homedir();

  const accounts: UsageAccount[] = [];
  const seenEndpoints = new Set<string>();

  if (env.SUBPOOL_API_BASE?.trim() && env.SUBPOOL_API_KEY?.trim()) {
    const input: SubpoolUsageInput = { source: "env" };
    const endpoint = await readSubpoolEndpoint(input, { env, home });
    if (endpoint) {
      const fingerprint = `${endpoint.baseUrl}:${hashAccountKey(endpoint.token)}`;
      seenEndpoints.add(fingerprint);
      accounts.push({
        key: hashAccountKey(fingerprint),
        label: endpointLabel(endpoint),
        harness: "Codex",
        provider: "codex",
        input,
      });
    }
  }

  for (const configPath of codexConfigPaths(env, home)) {
    const input: SubpoolUsageInput = { source: "codex_config", configPath };
    const endpoint = await readSubpoolEndpoint(input, { env, home });
    if (!endpoint) continue;
    const fingerprint = `${endpoint.baseUrl}:${hashAccountKey(endpoint.token)}`;
    if (seenEndpoints.has(fingerprint)) continue;
    seenEndpoints.add(fingerprint);
    accounts.push({
      key: hashAccountKey(fingerprint),
      label: endpointLabel(endpoint),
      harness: "Codex",
      provider: "codex",
      input: { ...input, providerKey: endpoint.providerKey },
    });
  }

  return accounts;
}

function endpointLabel(endpoint: SubpoolEndpoint): string {
  try {
    const url = new URL(endpoint.baseUrl);
    return `${endpoint.displayName || "Subpool"} (${url.host})`;
  } catch {
    return endpoint.displayName || "Subpool";
  }
}

function buildQuotaWindow({
  window,
  fallbackId,
  fallbackLabel,
  scope,
  summary = false,
}: {
  window: z.infer<typeof windowSchema> | null | undefined;
  fallbackId: string;
  fallbackLabel: string;
  scope?: { id: string; label: string };
  summary?: boolean;
}): UsageWindow[] {
  if (!window) return [];
  return [
    windowFromReportedDuration({
      durationSeconds: window.window_seconds ?? null,
      unknown: { id: fallbackId, label: fallbackLabel, shortLabel: "" },
      scope,
      summary,
      utilizationPct: window.used_percent,
      resetsAt:
        window.reset_at && window.reset_at > 0
          ? new Date(window.reset_at * 1000).toISOString()
          : null,
      tone: toneFromUsedPct(window.used_percent),
    }),
  ];
}

function formatTokens(count: number): string {
  if (count >= 1_000_000) return `${(count / 1_000_000).toFixed(2)}M`;
  if (count >= 1_000) return `${(count / 1_000).toFixed(1)}k`;
  return String(count);
}

export async function fetchUsage(
  rawInput: unknown,
  fetchApi: typeof fetch = fetch,
  lookup: LookupOptions = {},
): Promise<UsageReport> {
  const input = inputSchema.parse(rawInput);
  const endpoint = await readSubpoolEndpoint(input, lookup);
  if (!endpoint) throw new Error("Subpool configuration is no longer available");

  const quotaUrl = `${endpoint.baseUrl}/subpool/quota`;
  const response = await fetchApi(quotaUrl, {
    headers: {
      Authorization: `Bearer ${endpoint.token}`,
      Accept: "application/json",
    },
    redirect: "error",
    signal: AbortSignal.timeout(15_000),
  });

  if (response.status === 401 || response.status === 403) {
    return unavailable({ kind: "rejected", status: response.status, refreshedBy: "codex" });
  }
  if (response.status === 404) {
    throw new Error(
      `Subpool endpoint ${quotaUrl} returned 404 (upgrade Subpool to a build supporting GET /v1/subpool/quota)`,
    );
  }
  if (!response.ok) {
    throw new Error(`Subpool quota API returned ${response.status}`);
  }

  const data = quotaResponseSchema.parse(await response.json());

  const windows: UsageWindow[] = [
    ...buildQuotaWindow({
      window: data.quota.five_hour,
      fallbackId: "five_hour",
      fallbackLabel: "5-hour",
      summary: true,
    }),
    ...buildQuotaWindow({
      window: data.quota.weekly,
      fallbackId: "weekly",
      fallbackLabel: "Weekly",
      summary: true,
    }),
    ...buildQuotaWindow({
      window: data.quota.monthly,
      fallbackId: "monthly",
      fallbackLabel: "Monthly",
      summary: !data.quota.five_hour && !data.quota.weekly,
    }),
  ];

  if (data.pool.accounts_total > 1 && data.assigned_account) {
    const scope = { id: "assigned", label: "Assigned account" };
    windows.push(
      ...buildQuotaWindow({
        window: data.assigned_account.five_hour,
        fallbackId: "assigned_5h",
        fallbackLabel: "5-hour",
        scope,
      }),
      ...buildQuotaWindow({
        window: data.assigned_account.weekly,
        fallbackId: "assigned_weekly",
        fallbackLabel: "Weekly",
        scope,
      }),
    );
  }

  const balances: UsageBalance[] = [];
  if (data.quota.credits && (data.quota.credits.has_credits || data.quota.credits.remaining > 0)) {
    balances.push({
      id: "credits",
      label: "Prepaid credits",
      shortLabel: "cr",
      remaining: data.quota.credits.remaining,
      unit: "credits",
      tone: balanceToneFromRemaining(data.quota.credits.remaining),
    });
  }
  if (data.quota.copilot_credits) {
    const cc = data.quota.copilot_credits;
    balances.push({
      id: "copilot_credits",
      label: "Copilot credits",
      shortLabel: "cr",
      used: cc.used,
      remaining: cc.remaining,
      limit: cc.entitlement,
      unit: "credits",
      tone: toneFromUsedPct(usedPctOf(cc.used, cc.entitlement)),
    });
  }
  if (data.quota.openai_api_credits) {
    const oc = data.quota.openai_api_credits;
    balances.push({
      id: "openai_api_credits",
      label: oc.estimated ? "API credits (est.)" : "API credits",
      shortLabel: "",
      used: oc.used_usd,
      remaining: oc.remaining_usd,
      limit: oc.granted_usd,
      unit: "usd",
      tone: balanceToneFromRemaining(oc.remaining_usd),
    });
  }

  const details: Array<{ id: string; label: string; value: string }> = [
    {
      id: "pool",
      label: "Pool",
      value: `${data.pool.name} (${data.pool.accounts_available}/${data.pool.accounts_total} available)`,
    },
  ];
  if (data.api_key.usage) {
    const { today, total } = data.api_key.usage;
    details.push({
      id: "key_tokens_today",
      label: "Key tokens today (UTC)",
      value: `${formatTokens(today.input_tokens)} in / ${formatTokens(today.output_tokens)} out`,
    });
    details.push({
      id: "key_tokens_total",
      label: "Key tokens total",
      value: `${formatTokens(total.input_tokens)} in / ${formatTokens(total.output_tokens)} out`,
    });
  }

  const planParts = [
    data.pool.name,
    ...(data.quota.plan_types?.length ? [data.quota.plan_types.join("+")] : []),
  ].filter(Boolean);

  return {
    status: "available",
    planLabel: planParts.join(" · ") || "Subpool",
    windows,
    balances,
    details,
  };
}
