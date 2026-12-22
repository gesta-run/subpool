export type AccountStatus =
  | 'active'
  | 'cooling_down'
  | 'exhausted'
  | 'auth_failed'
  | 'disabled'

export interface ProviderAccount {
  id: string
  provider: string
  credential_type?: string
  display_name: string
  email?: string
  status: AccountStatus
  fast_mode_enabled?: boolean
  health_status?: 'unknown' | 'healthy' | 'unhealthy'
  last_checked_at?: string | null
  last_health_error_code?: string | null
  consecutive_health_failures?: number
  assigned_api_keys?: number
  quota_provider?: 'bailian_token_plan' | 'openai_api_credits'
  quota_authorized?: boolean
  quota_authorization_method?: 'browser' | 'ram' | 'costs'
  quota_access_key_id_hint?: string
  quota_snapshot?: {
    models?: Record<string, { displayName?: string; quotaInfo?: { remainingFraction: number; resetTime?: string } }>
    balance?: { granted_usd: number; used_usd: number; remaining_usd: number; paid_available_usd: number; expires_at?: number; estimated?: boolean; usage_through?: number; grant_start_at?: number }
    grant_depleted_at?: number
    plan_type?: string
    usage_allowed?: boolean
    limit_reason?: string
    remaining_percent?: number
    resets_at?: string
    five_hour?: QuotaWindow
    weekly?: QuotaWindow
    monthly?: QuotaWindow
    credits?: CreditsQuota | CodexCreditsQuota
  } | null
  quota_checked_at?: string | null
  last_quota_error_code?: string | null
  last_success_at?: string | null
  last_failure_at?: string | null
}

export interface ProviderModel {
  id: string
  display_name?: string
  description?: string
  is_default?: boolean
  reasoning_efforts?: string[]
  input_modalities?: string[]
}

export interface QuotaWindow {
  used_percent: number
  remaining_percent: number
  window_seconds: number
  reset_at: number
}

export interface CreditsQuota {
  used: number
  entitlement: number
  remaining: number
  remaining_percent: number
  unlimited: boolean
  overage_permitted: boolean
  overage_count: number
  reset_at?: number
}

export interface CodexCreditsQuota {
  has_credits: boolean
  unlimited: boolean
  balance: string | null
}

export interface CodexResetCredit {
	id: string
	reset_type: string
	status: string
	granted_at: number
	expires_at: number | null
	title?: string
	description?: string
}

export interface CodexResetCredits {
	available_count: number
	credits: CodexResetCredit[] | null
}

export interface CodexResetCreditsResponse {
	reset_credits: CodexResetCredits | null
}

export interface CodexResetConsumeResponse {
	outcome: 'reset' | 'alreadyRedeemed' | 'nothingToReset' | 'noCredit'
	reset_credits: CodexResetCredits | null
	quota_snapshot?: ProviderAccount['quota_snapshot']
}

export interface DefaultModel {
  model: string
  reasoning_effort: string
}

export interface GlobalSettings {
  default_model?: DefaultModel
  max_api_keys_per_account: number
  max_request_body_bytes: number
  max_inflight_request_body_bytes: number
  updated_at?: string
}

export interface PoolAccount {
  pool_id?: string
  provider_account_id: string
  display_name?: string
  status?: AccountStatus
  enabled?: boolean
  weight?: number
  priority?: number
}

export interface Pool {
  chat_credits?: { enabled: boolean }
  id: string
  name: string
  provider: string
  accounts?: PoolAccount[]
  account_count?: number
  enabled?: boolean
  created_at?: string
}

export interface APIKeyRecord {
  default_model?: DefaultModel
  id: string
  pool_id: string
  provider_account_id?: string
  pool_name?: string
  employee_id: string
  employee_name: string
  key_hint: string
  scopes?: string[]
  expires_at?: string | null
  revoked_at?: string | null
  last_used_at?: string | null
  created_at: string
}

export interface UsageRecord {
  api_key_id: string
  employee_name: string
  key_hint: string
  model: string
  input_tokens: number
  output_tokens: number
}

export interface UsageEmployeeSummary {
  employee_id: string
  employee_name: string
  key_count: number
  model_count: number
  input_tokens: number
  output_tokens: number
}

export interface UsageDetailsResponse {
  items: UsageRecord[]
  next_cursor: string
}

export interface UsageKeySummary {
  api_key_id: string
  employee_name: string
  key_hint: string
  input_tokens: number
  output_tokens: number
}

export interface UsageTotals {
  input_tokens: number
  output_tokens: number
}

export interface UsagePageResponse {
  items: UsageEmployeeSummary[]
  summary: UsageTotals
  top_keys: UsageKeySummary[]
  next_cursor: string
}
