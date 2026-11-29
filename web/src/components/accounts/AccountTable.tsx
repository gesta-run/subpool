import { ChevronIcon, FastIcon, PowerIcon, RefreshIcon, TrashIcon } from '../Icons'
import { Spinner } from '../Spinner'
import { AntigravityQuota } from './antigravity/Quota'
import type { ResetCreditState } from '../../hooks/useResetCredits'
import type { CodexCreditsQuota, CodexResetCredits, CreditsQuota, ProviderAccount, QuotaWindow } from '../../types'

function compactDate(value: Date) {
  return value.toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

function resetCreditExpiryLabel(credits: CodexResetCredits) {
  const expirations = (credits.credits ?? []).filter((credit) => credit.status === 'available' && credit.expires_at).map((credit) => credit.expires_at as number)
  return expirations.length === 0 ? 'Reset expiry not reported' : `Next reset expires ${compactDate(new Date(Math.min(...expirations) * 1000))}`
}

function ResetCreditControl({ state, busy, onRetry, onReset }: { state?: ResetCreditState; busy: boolean; onRetry: () => void; onReset: (creditID?: string) => void }) {
  if (!state || state.loading) return <div className="reset-credit reset-credit--inline reset-credit--loading">
    <div className="reset-credit__action"><div className="reset-credit__state" role="status"><Spinner /><span>Loading reset credits</span></div></div>
  </div>
  if (state.error) return <div className="reset-credit reset-credit--inline reset-credit--error">
    <div className="reset-credit__action"><div><strong>Reset status unavailable</strong><small>Try the account again.</small></div><button className="reset-credit__button" type="button" onClick={onRetry}>Retry</button></div>
  </div>
  if (!state.data) return <div className="reset-credit reset-credit--inline reset-credit--empty">
    <div className="reset-credit__action"><div><strong>Resets unavailable</strong><small>This plan did not report reset credits.</small></div></div>
  </div>
  const credit = state.data.credits?.find((item) => item.status === 'available')
  const count = state.data.available_count
  return <div className={`reset-credit reset-credit--inline ${count > 0 ? 'reset-credit--available' : 'reset-credit--empty'}`}>
    <div className="reset-credit__action">
      <div className="reset-credit__summary"><i aria-hidden="true" /><span className="reset-credit__copy"><strong>{count} {count === 1 ? 'reset' : 'resets'} available</strong><small>{count === 0 ? 'No earned resets available' : resetCreditExpiryLabel(state.data)}</small></span></div>
      {count > 0 ? <button className="reset-credit__button" type="button" onClick={() => onReset(credit?.id)} disabled={busy}>Reset credits</button> : null}
      {state.notice ? <small className="reset-credit__notice" role="status">{state.notice}</small> : null}
    </div>
  </div>
}

function statusLabel(status: ProviderAccount['status']) {
  return status === 'active' ? 'enabled' : status.replaceAll('_', ' ')
}

function healthLabel(status: ProviderAccount['health_status']) {
  return !status || status === 'unknown' ? 'unchecked' : status
}

function accountProviderLabel(account: ProviderAccount) {
  if (account.quota_provider === 'openai_api_credits') return 'OpenAI · API credits'
  if (account.quota_provider === 'bailian_token_plan') return 'Bailian · Token Plan subscription'
  if (account.credential_type === 'api_key') return 'OpenAI-compatible · API key'
  if (account.provider === 'copilot') return `${account.email || 'GitHub identity connected'} · GitHub Copilot subscription`
  if (account.provider === 'antigravity') return `${account.email || 'Google identity connected'} · Google Antigravity`
  return `${account.email || 'Email unavailable'} · Codex subscription`
}

function lastCheckedLabel(value: string) {
  const checkedAt = new Date(value)
  const now = new Date()
  const sameDay = checkedAt.getFullYear() === now.getFullYear() && checkedAt.getMonth() === now.getMonth() && checkedAt.getDate() === now.getDate()
  const time = checkedAt.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
  return sameDay ? `Today · ${time}` : `${checkedAt.toLocaleDateString([], { month: 'short', day: 'numeric' })} · ${time}`
}

function CapacityMeter({ accountName, label, window, credits, usageBlocked, quotaIsLastKnown }: { accountName: string; label: string; window: QuotaWindow; credits?: CodexCreditsQuota; usageBlocked: boolean; quotaIsLastKnown: boolean }) {
  const remaining = Math.round(Math.max(0, Math.min(100, window.remaining_percent)))
  const capacityLabel = usageBlocked ? `reported ${label} capacity` : quotaIsLastKnown ? `last known ${label} capacity` : `${label} capacity`
  return <div className="capacity">
    <span className="capacity__heading"><span className="capacity__label"><strong>{remaining}%</strong> {capacityLabel}</span>{credits ? <CodexCreditsInline credits={credits} /> : null}</span>
    <div role="progressbar" aria-label={`${accountName} ${label} usage remaining`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={remaining}><i style={{ width: `${remaining}%` }} /></div>
    <small>{window.reset_at ? `Resets ${compactDate(new Date(window.reset_at * 1000))}` : 'Reset time unavailable'}</small>
  </div>
}

function creditCount(value: number) {
  return new Intl.NumberFormat([], { maximumFractionDigits: 2 }).format(value)
}

function codexCreditBalance(value: string | null) {
  if (!value?.trim()) return undefined
  const balance = Number(value)
  return Number.isFinite(balance) && balance >= 0 ? new Intl.NumberFormat([], { maximumFractionDigits: 0 }).format(balance) : undefined
}

function CodexCreditsInline({ credits }: { credits: CodexCreditsQuota }) {
  const balance = codexCreditBalance(credits.balance)
  return <span className="capacity__credits">{' with '}<strong>{credits.unlimited ? 'Unlimited' : balance ?? 'Available'}</strong> AI credits</span>
}

function CopilotCreditsMeter({ accountName, credits, quotaIsLastKnown }: { accountName: string; credits: CreditsQuota; quotaIsLastKnown: boolean }) {
  const remaining = Math.round(Math.max(0, Math.min(100, credits.remaining_percent)))
  const prefix = quotaIsLastKnown ? 'Last known · ' : ''
  if (credits.unlimited) return <div className="capacity"><span><strong>Unlimited</strong> AI credits</span><small>{prefix}No included credit limit reported</small></div>
  return <div className="capacity">
    <span><strong>{creditCount(credits.remaining)} / {creditCount(credits.entitlement)}</strong> AI credits</span>
    <div role="progressbar" aria-label={`${accountName} AI credits remaining`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={remaining}><i style={{ width: `${remaining}%` }} /></div>
    <small>{prefix}{credits.reset_at ? `Resets ${compactDate(new Date(credits.reset_at * 1000))}` : `${creditCount(credits.remaining)} included credits remaining`}</small>
    <small>{credits.overage_permitted ? `${creditCount(credits.overage_count)} additional credits used` : 'Additional usage disabled'}</small>
  </div>
}

function CodexCreditsBalance({ credits, quotaIsLastKnown }: { credits: CodexCreditsQuota; quotaIsLastKnown: boolean }) {
  const prefix = quotaIsLastKnown ? 'Last known · ' : ''
  if (credits.unlimited) return <div className="capacity"><span><strong>Unlimited</strong> AI credits</span><small>{prefix}No credit limit reported</small></div>
  const balance = codexCreditBalance(credits.balance)
  return <div className="capacity">
    <span><strong>{balance ?? 'Available'}</strong> AI credits</span>
    <small>{prefix}{balance ? 'Available credit balance' : 'Credit balance not reported'}</small>
  </div>
}

function isCopilotCredits(credits: CreditsQuota | CodexCreditsQuota | undefined): credits is CreditsQuota {
  return Boolean(credits && 'remaining' in credits)
}

function isCodexCredits(credits: CreditsQuota | CodexCreditsQuota | undefined): credits is CodexCreditsQuota {
  return Boolean(credits && 'has_credits' in credits)
}

export function AccountTable({ accounts, busyID, resetBusyID, resetStates, onModels, onRefresh, onResetLoad, onReset, onFastMode, onToggle, onRemove, onQuotaAuthorize }: { accounts: ProviderAccount[]; busyID: string; resetBusyID: string; resetStates: Record<string, ResetCreditState>; onModels: (account: ProviderAccount) => void; onRefresh: (account: ProviderAccount) => void; onResetLoad: (account: ProviderAccount) => void; onReset: (account: ProviderAccount, creditID?: string) => void; onFastMode: (account: ProviderAccount) => void; onToggle: (account: ProviderAccount) => void; onRemove: (account: ProviderAccount) => void; onQuotaAuthorize?: (account: ProviderAccount) => void }) {
  return <div className="table-frame account-table-frame"><table className="account-table">
    <caption className="sr-only">Connected provider accounts, health, subscription capacity, credits, and actions</caption>
    <colgroup><col className="account-table__account" /><col className="account-table__health" /><col className="account-table__subscription" /><col className="account-table__actions" /></colgroup>
    <thead><tr><th>Account</th><th>Health</th><th>Subscription &amp; credits</th><th>Actions</th></tr></thead>
    <tbody>{accounts.map((account) => {
      const fiveHour = account.quota_snapshot?.five_hour
      const weekly = account.quota_snapshot?.weekly
      const monthly = account.quota_snapshot?.monthly
      const quotaCredits = account.quota_snapshot?.credits
      const copilotCredits = account.provider === 'copilot' && isCopilotCredits(quotaCredits) ? quotaCredits : undefined
      const codexCredits = account.provider === 'codex' && isCodexCredits(quotaCredits) && (quotaCredits.has_credits || quotaCredits.unlimited) ? quotaCredits : undefined
      const usageBlocked = account.status === 'exhausted' || account.quota_snapshot?.usage_allowed === false
      const busy = busyID === account.id || resetBusyID === account.id
      const health = account.health_status ?? 'unknown'
      const effectiveStatus = usageBlocked && account.status === 'active' ? 'exhausted' : account.status
      const unavailable = effectiveStatus !== 'active'
      const degraded = !unavailable && health !== 'unhealthy' && (account.consecutive_health_failures ?? 0) > 0
      const healthStatus = degraded ? 'unknown' : health
      const quotaIsLastKnown = !account.quota_checked_at || Boolean(account.last_quota_error_code)
      const availabilityLabel = unavailable ? statusLabel(effectiveStatus) : degraded ? 'degraded' : healthLabel(health)
      const routingLabel = usageBlocked ? 'Routing suspended' : unavailable ? `${healthLabel(health)} health` : health === 'unhealthy' ? 'Routing suspended' : degraded ? 'Routing enabled while retrying' : 'Routing enabled'
      const isCodexSubscription = account.provider === 'codex' && account.credential_type !== 'api_key'
      const hasLimitWindow = Boolean(fiveHour || weekly || monthly)
      return <tr key={account.id}>
        <td data-label="Account"><button className="account-detail-button" type="button" aria-label={`View supported models for ${account.display_name}`} onClick={() => onModels(account)}><span className="account-detail-button__avatar" aria-hidden="true">{account.display_name.trim().charAt(0).toUpperCase() || '?'}</span><span className="account-detail-button__copy"><span className="account-detail-button__title"><strong>{account.display_name}</strong><ChevronIcon /></span><small>{accountProviderLabel(account)}</small></span></button></td>
        <td data-label="Health"><div className="account-health"><span className={`status ${unavailable ? `status--${effectiveStatus}` : `status--health-${healthStatus}`}`}><i />{availabilityLabel}</span><small>{routingLabel}</small><small className="account-health__checked" title={account.last_checked_at ? new Date(account.last_checked_at).toLocaleString() : undefined}>{account.last_checked_at ? `Checked ${lastCheckedLabel(account.last_checked_at)}` : 'Not checked yet'}</small>{account.last_health_error_code ? <small className="health-error">{account.last_health_error_code.replaceAll('_', ' ')}</small> : null}</div></td>
        <td data-label="Subscription and credits"><div className="subscription-summary">{account.quota_provider === 'openai_api_credits' ? <OpenAIBalance account={account} /> : account.provider === 'antigravity' ? <AntigravityQuota account={account} /> : copilotCredits ? <CopilotCreditsMeter accountName={account.display_name} credits={copilotCredits} quotaIsLastKnown={quotaIsLastKnown} /> : <>{hasLimitWindow ? <div className="subscription-capacities">{fiveHour ? <CapacityMeter accountName={account.display_name} label="5-hour" window={fiveHour} credits={!weekly ? codexCredits : undefined} usageBlocked={usageBlocked} quotaIsLastKnown={quotaIsLastKnown} /> : null}{weekly ? <CapacityMeter accountName={account.display_name} label="weekly" window={weekly} credits={codexCredits} usageBlocked={usageBlocked} quotaIsLastKnown={quotaIsLastKnown} /> : null}{monthly ? <CapacityMeter accountName={account.display_name} label="monthly" window={monthly} usageBlocked={usageBlocked} quotaIsLastKnown={quotaIsLastKnown} /> : null}</div> : null}{codexCredits && !hasLimitWindow ? <CodexCreditsBalance credits={codexCredits} quotaIsLastKnown={quotaIsLastKnown} /> : null}{codexCredits || isCodexSubscription ? <ResetCreditControl state={resetStates[account.id]} busy={busy} onRetry={() => onResetLoad(account)} onReset={(creditID) => onReset(account, creditID)} /> : null}{!hasLimitWindow && !codexCredits ? <div className="subscription-summary__empty"><strong>{account.quota_provider === 'bailian_token_plan' ? 'Token Plan quota unavailable' : account.credential_type === 'api_key' ? 'External API' : account.provider === 'copilot' ? 'Credits unavailable' : 'Usage unavailable'}</strong><small>{account.quota_provider === 'bailian_token_plan' ? 'Connect quota authorization to read usage' : account.credential_type === 'api_key' ? 'Quota is managed upstream' : account.provider === 'copilot' ? 'No AI credit quota reported' : 'No subscription quota reported'}</small></div> : null}</>}{account.quota_provider === 'bailian_token_plan' || account.quota_provider === 'openai_api_credits' ? <BailianQuotaStatus account={account} busy={busy} onAuthorize={onQuotaAuthorize} /> : null}</div></td>
        <td><div className="row-actions">{account.provider === 'codex' && account.credential_type !== 'api_key' ? <button className={`row-action-button ${account.fast_mode_enabled ? 'row-action-button--active' : ''}`} type="button" aria-label={`${account.fast_mode_enabled ? 'Disable' : 'Enable'} Fast mode for ${account.display_name}`} aria-pressed={Boolean(account.fast_mode_enabled)} title={account.fast_mode_enabled ? 'Disable Fast mode' : 'Enable Fast mode'} onClick={() => onFastMode(account)} disabled={busy}><FastIcon /></button> : null}<button className="row-action-button" type="button" aria-label={`${account.provider === 'codex' && account.credential_type !== 'api_key' ? 'Refresh credentials and quota' : account.provider === 'copilot' ? 'Refresh AI credits' : account.quota_provider === 'openai_api_credits' ? 'Refresh balance and health' : account.quota_provider === 'bailian_token_plan' ? 'Refresh quota and health' : 'Check health'} for ${account.display_name}`} title={account.provider === 'codex' && account.credential_type !== 'api_key' ? 'Refresh credentials and quota' : account.provider === 'copilot' ? 'Refresh AI credits' : account.quota_provider === 'openai_api_credits' ? 'Refresh balance and health' : account.quota_provider === 'bailian_token_plan' ? 'Refresh quota and health' : 'Check health'} onClick={() => onRefresh(account)} disabled={busy}>{busyID === account.id ? <Spinner /> : <RefreshIcon />}</button><button className="row-action-button" type="button" aria-label={`${account.status === 'disabled' ? 'Enable' : 'Disable'} ${account.display_name}`} title={account.status === 'disabled' ? 'Enable account' : 'Disable account'} onClick={() => onToggle(account)} disabled={busy}><PowerIcon /></button><button className="row-action-button row-action-button--danger" type="button" aria-label={`Remove ${account.display_name}`} title="Remove account" onClick={() => onRemove(account)} disabled={busy}><TrashIcon /></button></div></td>
      </tr>
    })}</tbody>
  </table></div>
}

function hasRecentBillingRead(account: ProviderAccount) {
  if (!Number.isFinite(account.quota_snapshot?.balance?.remaining_usd) || needsGrantVerification(account)) return false
  const checked = Date.parse(account.quota_checked_at || '')
  const now = Date.now()
  const costsRead = (account.quota_snapshot?.costs_behind_checked_at ?? 0) * 1000
  const latest = costsRead <= now + 60_000 ? Math.max(checked, costsRead) : checked
  return Number.isFinite(checked) && checked <= now + 60_000 && now - latest <= (16 * 60 + 15) * 60_000
}

function needsGrantVerification(account: ProviderAccount) {
  const balance = account.quota_snapshot?.balance
  return account.status === 'exhausted' && !(account.quota_snapshot?.grant_depleted_at || 0)
    && Boolean(balance?.estimated && balance.remaining_usd > 0)
}

function BailianQuotaStatus({ account, busy, onAuthorize }: { account: ProviderAccount; busy: boolean; onAuthorize?: (account: ProviderAccount) => void }) {
  const billing = account.quota_provider === 'openai_api_credits'
  const error = account.last_quota_error_code
  const rateLimited = billing && error === 'quota_probe_rate_limited'
  const authorized = Boolean(account.quota_authorized)
  const fresh = billing && hasRecentBillingRead(account)
  const costsBehind = billing && Boolean(account.quota_snapshot?.costs_behind_checked_at)
  const failed = Boolean(error) || !authorized || (billing && !fresh)
  const recentRateLimit = rateLimited && authorized && fresh
    && Date.now() - Date.parse(account.quota_checked_at || '') <= 2 * 60 * 60 * 1000
  const attention = failed && !recentRateLimit
  const authorizationError = error === 'quota_authorization_expired'
  const expiredMessage = account.quota_authorization_method === 'costs' ? 'Admin authorization rejected; check the key and Costs read access' : 'Browser authorization expired; sign in again'
  const quotaLabel = authorizationError ? 'Authorization expired' : error === 'quota_permission_denied' ? 'Permission required' : error === 'quota_authorization_required' || !authorized ? 'Authorization required' : error ? 'Quota refresh failed' : 'Quota connected'
  const quotaMessage = error === 'quota_authorization_required' ? 'Quota authorization required' : authorizationError ? expiredMessage : error === 'quota_permission_denied' ? 'Grant Token Plan access to this console identity in Bailian' : error ? account.quota_snapshot ? 'Quota refresh failed; showing last known usage' : 'Quota refresh failed' : ''
  const billingMessage = authorizationError ? expiredMessage
    : !authorized || error === 'quota_authorization_required' ? 'Connect billing to refresh the balance'
    : rateLimited ? 'OpenAI rate limit (429)'
    : failed && account.quota_checked_at ? 'Showing the last known balance'
    : costsBehind && !failed ? 'Costs data is behind; showing the last known balance'
    : ''
  const label = billing ? failed ? 'Billing refresh failed' : 'Billing refresh succeeded' : quotaLabel
  const message = billing ? billingMessage : quotaMessage
  const indicator = attention ? ' quota-authorization--attention' : recentRateLimit ? ' quota-authorization--muted' : ''
  return <div className={`reset-credit quota-authorization${indicator}`}>
    <div className="reset-credit__action">
      <div className="reset-credit__summary"><i aria-hidden="true" /><span className="reset-credit__copy">
        <strong>{label}</strong>
        {message ? <small>{message}</small> : null}
        {account.quota_checked_at ? <small>{billing && (failed || costsBehind) ? 'Last updated' : 'Updated'} {lastCheckedLabel(account.quota_checked_at)}</small> : null}
      </span></div>
      {onAuthorize ? <button className="reset-credit__button" type="button" disabled={busy} onClick={() => onAuthorize(account)}>{billing ? account.quota_authorized ? 'Manage billing' : 'Connect billing' : account.quota_authorized ? 'Manage quota' : 'Connect quota'}</button> : null}
    </div>
  </div>
}

function billingDate(seconds: number) {
  return new Date(seconds * 1000).toLocaleString('en-US', { timeZone: 'Asia/Shanghai', year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false }) + ' · Beijing time'
}

function APIGrantMeter({ accountName, remaining, label }: { accountName: string; remaining: number; label: string }) {
  const rounded = Math.round(remaining * 10) / 10
  const percent = rounded === 0 && remaining > 0 ? '<0.1%' : rounded === 100 && remaining < 100 ? '>99.9%' : `${rounded}%`
  return <>
    <span className="capacity__heading"><span className="capacity__label"><strong>{percent}</strong> {label}</span></span>
    <div role="progressbar" aria-label={`${accountName} API credits remaining`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={remaining}><i style={{ width: `${remaining}%` }} /></div>
  </>
}

function OpenAIBalance({ account }: { account: ProviderAccount }) {
  const balance = account.quota_snapshot?.balance
  if (!balance || !Number.isFinite(balance.remaining_usd)) return <div className="subscription-summary__empty"><strong>{account.quota_authorized ? 'Balance unavailable' : 'Balance not connected'}</strong></div>
  const depletedAt = account.quota_snapshot?.grant_depleted_at
  if (depletedAt && depletedAt > 0) {
    return <div className="capacity">
      <APIGrantMeter accountName={account.display_name} remaining={0} label="API credits remaining" />
      <small>$0.00 · Credit Grants verified</small>
      <small>{billingDate(depletedAt)}</small>
    </div>
  }
  if (needsGrantVerification(account)) {
    return <div className="capacity">
      <span><strong>API quota unavailable</strong></span>
      <small>Verify the balance in Credit Grants</small>
      <small>Previous Costs estimate: ${balance.remaining_usd.toFixed(2)}{balance.usage_through ? ` · Costs through ${billingDate(balance.usage_through)}` : ''}</small>
    </div>
  }
  const stale = !account.quota_authorized || Boolean(account.last_quota_error_code)
    || Boolean(account.quota_snapshot?.costs_behind_checked_at) || !hasRecentBillingRead(account)
  const label = stale ? balance.estimated ? 'last known estimate' : 'last known API credits' : balance.estimated ? 'estimated API credits remaining' : 'API credits remaining'
  const showMeter = Number.isFinite(balance.granted_usd) && balance.granted_usd > 0
    && balance.remaining_usd >= 0 && balance.remaining_usd <= balance.granted_usd && !balance.paid_available_usd
  const remaining = `$${balance.remaining_usd.toFixed(2)}`
  return <div className="capacity">
    {showMeter ? <APIGrantMeter accountName={account.display_name} remaining={balance.remaining_usd / balance.granted_usd * 100} label={label} /> : <span><strong>{remaining}</strong> {label}</span>}
    <small>{showMeter ? `${remaining} of $${balance.granted_usd.toFixed(2)} granted` : `$${balance.used_usd.toFixed(2)} ${balance.estimated ? 'reported cost' : 'used'} / $${balance.granted_usd.toFixed(2)} granted`}</small>
    {balance.estimated ? <small>{balance.usage_through ? `Costs through ${billingDate(balance.usage_through)}` : 'No cost records reported yet'}</small> : null}
    <small>{balance.expires_at ? `Credits expire ${billingDate(balance.expires_at)}` : 'Credit expiry not reported'}</small>
  </div>
}
