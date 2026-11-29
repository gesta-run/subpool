import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { ResetCreditState } from '../../hooks/useResetCredits'
import type { ProviderAccount } from '../../types'
import { AccountTable } from './AccountTable'

const baseAccount: ProviderAccount = {
  id: 'account-1',
  provider: 'codex',
  credential_type: 'subscription',
  display_name: 'Team account',
  status: 'active',
  health_status: 'healthy',
  quota_checked_at: '2026-09-10T08:00:00Z',
  quota_snapshot: {
    weekly: {
      used_percent: 25,
      remaining_percent: 75,
      window_seconds: 604800,
      reset_at: 1900000000,
    },
  },
}

function renderTable(account: ProviderAccount, resetStates: Record<string, ResetCreditState> = {}, options: { onQuotaAuthorize?: (account: ProviderAccount) => void; busyID?: string } = {}) {
  const noop = vi.fn()
  return render(<AccountTable
    accounts={[account]}
    busyID={options.busyID ?? ''}
    resetBusyID=""
    resetStates={resetStates}
    onModels={noop}
    onRefresh={noop}
    onResetLoad={noop}
    onReset={noop}
    onFastMode={noop}
    onToggle={noop}
    onRemove={noop}
    onQuotaAuthorize={options.onQuotaAuthorize}
  />)
}

describe('AccountTable health states', () => {
  it('aligns quota authorization with reset-credit secondary actions', () => {
    const onQuotaAuthorize = vi.fn()
    const account: ProviderAccount = { ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'bailian_token_plan', quota_authorized: true, last_quota_error_code: 'quota_authorization_expired' }
    renderTable(account, {}, { onQuotaAuthorize })
    const button = screen.getByRole('button', { name: 'Manage quota' })
    expect(button.parentElement).toHaveClass('reset-credit__action')
    expect(button.closest('.quota-authorization')).toHaveClass('reset-credit', 'quota-authorization--attention')
    expect(screen.getByText('Authorization expired')).toBeInTheDocument()
    expect(screen.getByText('Browser authorization expired; sign in again')).toBeInTheDocument()
    expect(screen.getByText(/^Updated /)).toBeInTheDocument()
    fireEvent.click(button)
    expect(onQuotaAuthorize).toHaveBeenCalledWith(account)
  })

  it('disables quota authorization while the account is busy', () => {
    const onQuotaAuthorize = vi.fn()
    renderTable({ ...baseAccount, provider: 'openai_compatible', quota_provider: 'bailian_token_plan' }, {}, { onQuotaAuthorize, busyID: baseAccount.id })
    const button = screen.getByRole('button', { name: 'Connect quota' })
    expect(button).toBeDisabled()
    fireEvent.click(button)
    expect(onQuotaAuthorize).not.toHaveBeenCalled()
  })

  it('shows healthy quota authorization without a stale warning', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', quota_provider: 'bailian_token_plan', quota_authorized: true })
    expect(screen.getByText('Quota connected').closest('.quota-authorization')).not.toHaveClass('quota-authorization--attention')
    expect(screen.queryByText('Authorization required')).not.toBeInTheDocument()
  })
  it('displays a monthly-only Token Plan without inventing other windows', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'bailian_token_plan', quota_authorized: true, quota_snapshot: { monthly: { used_percent: 30, remaining_percent: 70, window_seconds: 0, reset_at: 1901000000 } } })
    expect(screen.getByText('monthly capacity')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /monthly usage remaining/i })).toHaveAttribute('aria-valuenow', '70')
    expect(screen.queryByText('Token Plan quota unavailable')).not.toBeInTheDocument()
    expect(screen.queryByText('weekly capacity')).not.toBeInTheDocument()
    expect(screen.queryByText('5-hour capacity')).not.toBeInTheDocument()
  })

  it('displays Token Plan windows and a separate quota permission warning', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'bailian_token_plan', quota_authorized: true, last_quota_error_code: 'quota_permission_denied' })
    expect(screen.getByText('Bailian · Token Plan subscription')).toBeInTheDocument()
    expect(screen.getByText('75%')).toBeInTheDocument()
    expect(screen.getByText('last known weekly capacity')).toBeInTheDocument()
    expect(screen.getByText('Grant Token Plan access to this console identity in Bailian')).toBeInTheDocument()
    expect(screen.getByText('Routing enabled')).toBeInTheDocument()
    expect(screen.queryByText('Quota is managed upstream')).not.toBeInTheDocument()
  })

  it('does not invent quota before Token Plan authorization', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'bailian_token_plan', quota_snapshot: null })
    expect(screen.getByText('Token Plan quota unavailable')).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
  })
  it('groups availability and the latest check in the health column', () => {
    renderTable({ ...baseAccount, last_checked_at: '2026-09-10T08:00:00Z' })

    expect(screen.getByRole('columnheader', { name: 'Health' })).toBeInTheDocument()
    expect(screen.queryByRole('columnheader', { name: 'Last checked' })).not.toBeInTheDocument()
    expect(screen.getByText(/^Checked /)).toBeInTheDocument()
  })

  it('shows both Codex subscription limit windows', () => {
    renderTable({
      ...baseAccount,
      quota_snapshot: {
        five_hour: {
          used_percent: 40,
          remaining_percent: 60,
          window_seconds: 18000,
          reset_at: 1899500000,
        },
        weekly: baseAccount.quota_snapshot!.weekly,
      },
    })

    expect(screen.getByText('5-hour capacity')).toBeInTheDocument()
    expect(screen.getByText('weekly capacity')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /5-hour usage remaining/i })).toHaveAttribute('aria-valuenow', '60')
    expect(screen.getByRole('progressbar', { name: /weekly usage remaining/i })).toHaveAttribute('aria-valuenow', '75')
  })

  it('shows a 5-hour-only Codex Plus limit', () => {
    renderTable({
      ...baseAccount,
      quota_snapshot: {
        plan_type: 'plus',
        five_hour: {
          used_percent: 25,
          remaining_percent: 75,
          window_seconds: 18000,
          reset_at: 1899500000,
        },
      },
    })

    expect(screen.getByText('5-hour capacity')).toBeInTheDocument()
    expect(screen.queryByText('Usage unavailable')).not.toBeInTheDocument()
  })

  it('shows Codex AI credits alongside subscription capacity', () => {
    const { container } = renderTable({
      ...baseAccount,
      quota_snapshot: {
        ...baseAccount.quota_snapshot,
        credits: {
          has_credits: true,
          unlimited: false,
          balance: '499',
        },
      },
    })

    expect(screen.getByText('weekly capacity')).toBeInTheDocument()
    expect(screen.getByText('499')).toBeInTheDocument()
    expect(container.querySelector('.capacity__heading')).toHaveTextContent('weekly capacity with 499 AI credits')
    expect(screen.queryByText('Available credit balance')).not.toBeInTheDocument()
  })

  it('preserves a reported zero Codex AI credit balance', () => {
    const { container } = renderTable({
      ...baseAccount,
      quota_snapshot: {
        ...baseAccount.quota_snapshot,
        credits: {
          has_credits: true,
          unlimited: false,
          balance: '0',
        },
      },
    })

    expect(container.querySelector('.capacity__heading')).toHaveTextContent('weekly capacity with 0 AI credits')
    expect(container.querySelector('.capacity__heading')).not.toHaveTextContent('Available AI credits')
  })

  it('keeps AI credits with capacity and expiry with reset credits', () => {
    const { container } = renderTable({
      ...baseAccount,
      last_quota_error_code: 'quota_probe_rate_limited',
      quota_snapshot: {
        ...baseAccount.quota_snapshot,
        credits: {
          has_credits: true,
          unlimited: false,
          balance: '48200',
        },
      },
    }, {
      'account-1': {
        loading: false,
        notice: 'Full reset applied. Quota has been refreshed.',
        data: {
          available_count: 3,
          credits: [{
            id: 'reset-1',
            reset_type: 'full',
            status: 'available',
            granted_at: 1899000000,
            expires_at: 1900000000,
          }],
        },
      },
    })

    const heading = container.querySelector('.capacity__heading')
    const reset = container.querySelector('.reset-credit')
    expect(heading).toHaveTextContent('weekly capacity with 48,200 AI credits')
    expect(reset).not.toHaveTextContent('AI credits')
    expect(screen.getByText('3 resets available')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reset credits' })).toBeInTheDocument()
    expect(screen.getByText(/^Next reset expires /)).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('Full reset applied')
  })

  it('shows remaining GitHub Copilot subscription capacity in AI credits', () => {
    renderTable({
      ...baseAccount,
      provider: 'copilot',
      credential_type: 'subscription_oauth',
      quota_snapshot: {
        plan_type: 'pro_plus',
        usage_allowed: true,
        credits: {
          used: 375,
          entitlement: 1500,
          remaining: 1125,
          remaining_percent: 75,
          unlimited: false,
          overage_permitted: false,
          overage_count: 0,
          reset_at: 1790812800,
        },
      },
    })

    expect(screen.getByText('1,125 / 1,500')).toBeInTheDocument()
    expect(screen.getByText('AI credits')).toBeInTheDocument()
    expect(screen.getByText('Additional usage disabled')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /AI credits remaining/i })).toHaveAttribute('aria-valuenow', '75')
    expect(screen.getByRole('button', { name: 'Refresh AI credits for Team account' })).toBeInTheDocument()
    expect(screen.queryByText('Usage unavailable')).not.toBeInTheDocument()
  })

  it('shows the account-level Fast mode state', () => {
    renderTable({ ...baseAccount, fast_mode_enabled: true })
    expect(screen.getByRole('button', { name: 'Disable Fast mode for Team account' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('does not offer Fast mode for OpenAI-compatible accounts', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key' })
    expect(screen.queryByRole('button', { name: /Fast mode/ })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check health for Team account' })).toBeInTheDocument()
  })

  it('shows an active account as degraded while a failed probe is being retried', () => {
    renderTable({
      ...baseAccount,
      consecutive_health_failures: 1,
      last_health_error_code: 'provider_unavailable',
      last_quota_error_code: 'provider_unavailable',
    })

    expect(screen.getByText('degraded')).toBeInTheDocument()
    expect(screen.getByText('Routing enabled while retrying')).toBeInTheDocument()
    expect(screen.getByText('last known weekly capacity')).toBeInTheDocument()
    expect(screen.getByText('provider unavailable')).toBeInTheDocument()
  })

  it('shows routing as suspended after repeated probe failures', () => {
    renderTable({
      ...baseAccount,
      health_status: 'unhealthy',
      consecutive_health_failures: 3,
      last_health_error_code: 'provider_unavailable',
      last_quota_error_code: 'provider_unavailable',
    })

    expect(screen.getByText('unhealthy')).toBeInTheDocument()
    expect(screen.getByText('Routing suspended')).toBeInTheDocument()
    expect(screen.getByText('last known weekly capacity')).toBeInTheDocument()
  })

  it('labels cached capacity as last known when quota probing is rate limited', () => {
    renderTable({
      ...baseAccount,
      health_status: 'unknown',
      last_health_error_code: 'quota_probe_rate_limited',
      last_quota_error_code: 'quota_probe_rate_limited',
    })

    expect(screen.getByText('unchecked')).toBeInTheDocument()
    expect(screen.getByText('last known weekly capacity')).toBeInTheDocument()
    expect(screen.getByText('quota probe rate limited')).toBeInTheDocument()
  })

  it('keeps cached capacity marked as last known after a successful model request', () => {
    renderTable({
      ...baseAccount,
      health_status: 'healthy',
      last_success_at: '2026-09-10T08:01:00Z',
      last_quota_error_code: 'quota_probe_rate_limited',
    })

    expect(screen.getByText('healthy')).toBeInTheDocument()
    expect(screen.getByText('Routing enabled')).toBeInTheDocument()
    expect(screen.getByText('last known weekly capacity')).toBeInTheDocument()
  })

  it('keeps reported capacity visible when the provider blocks usage', () => {
    renderTable({
      ...baseAccount,
      status: 'exhausted',
    })

    expect(screen.getByText('75%')).toBeInTheDocument()
    expect(screen.getByText('reported weekly capacity')).toBeInTheDocument()
    expect(screen.getByText('Routing suspended')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /weekly usage remaining/i })).toHaveAttribute('aria-valuenow', '75')
  })

  it('shows each reported window while suspended by the 5-hour limit', () => {
    renderTable({
      ...baseAccount,
      quota_snapshot: {
        usage_allowed: false,
        five_hour: {
          used_percent: 100,
          remaining_percent: 0,
          window_seconds: 18000,
          reset_at: 1899500000,
        },
        weekly: {
          used_percent: 40,
          remaining_percent: 60,
          window_seconds: 604800,
          reset_at: 1900000000,
        },
      },
    })

    expect(screen.getByText('exhausted')).toBeInTheDocument()
    expect(screen.getByText('Routing suspended')).toBeInTheDocument()
    expect(screen.getByText('0%')).toBeInTheDocument()
    expect(screen.getByText('60%')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /5-hour usage remaining/i })).toHaveAttribute('aria-valuenow', '0')
    expect(screen.getByRole('progressbar', { name: /weekly usage remaining/i })).toHaveAttribute('aria-valuenow', '60')
  })
})

describe('OpenAI API balance', () => {
  it('keeps a normally cached estimate fresh between the two daily checks', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_authorized: true, quota_checked_at: new Date(Date.now() - 15 * 60 * 60 * 1000).toISOString(), quota_snapshot: { plan_type: 'openai_api_credits', balance: { remaining_usd: 37.5, used_usd: 12.5, granted_usd: 50, paid_available_usd: 0, estimated: true } } })
    expect(screen.getByText('estimated API credits remaining')).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '75')
    expect(screen.getByText('Billing refresh succeeded')).toBeInTheDocument()
    expect(screen.queryByText('last known estimate')).not.toBeInTheDocument()
  })

  it.each([30, 120, 121])('warns about rate limits only after the last success is over two hours old (%i minutes)', (age) => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_authorized: true, quota_checked_at: new Date(Date.now() - age * 60 * 1000 + 1000).toISOString(), last_quota_error_code: 'quota_probe_rate_limited', quota_snapshot: { plan_type: 'openai_api_credits', balance: { remaining_usd: 37.5, used_usd: 12.5, granted_usd: 50, paid_available_usd: 0, estimated: true } } })
    const status = screen.getByText('Billing refresh failed').closest('.quota-authorization')
    if (age > 120) {
      expect(status).toHaveClass('quota-authorization--attention')
    } else {
      expect(status).toHaveClass('quota-authorization--muted')
      expect(status).not.toHaveClass('quota-authorization--attention')
    }
    expect(screen.getByText('last known estimate')).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '75')
    expect(screen.getByText('OpenAI rate limit (429)')).toBeInTheDocument()
    expect(screen.getByText(/^Last updated /)).toBeInTheDocument()
    expect(screen.getByText('Routing enabled')).toBeInTheDocument()
  })

  it('marks a stale balance as failed even when no upstream error was saved', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_authorized: true, quota_checked_at: new Date(Date.now() - 17 * 60 * 60 * 1000).toISOString(), quota_snapshot: { plan_type: 'openai_api_credits', balance: { remaining_usd: 37.5, used_usd: 12.5, granted_usd: 50, paid_available_usd: 0 } } })
    expect(screen.getByText('Billing refresh failed').closest('.quota-authorization')).toHaveClass('quota-authorization--attention')
    expect(screen.getByText('last known API credits')).toBeInTheDocument()
  })

  it('reports a successful Costs read while preserving the old balance and timestamp', () => {
    renderTable({
      ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits',
      quota_authorized: true, quota_checked_at: new Date(Date.now() - 20 * 60 * 60 * 1000).toISOString(),
      quota_snapshot: { plan_type: 'openai_api_credits', costs_behind_checked_at: Math.floor(Date.now() / 1000),
        balance: { remaining_usd: 37.5, used_usd: 12.5, granted_usd: 50, paid_available_usd: 0 } },
    })
    expect(screen.getByText('Billing refresh succeeded')).toBeInTheDocument()
    expect(screen.getByText('Costs data is behind; showing the last known balance')).toBeInTheDocument()
    expect(screen.getByText(/^Last updated /)).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '75')
  })

  it('shows dollars and billing expiry, and labels expired authorization without disabling model routing', () => {
    // Illustrative values only.
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_authorized: true, last_quota_error_code: 'quota_authorization_expired', quota_snapshot: { plan_type: 'openai_api_credits', balance: { remaining_usd: 37.5, used_usd: 12.5, granted_usd: 50, paid_available_usd: 0, expires_at: 1900000000 } } }, {}, { onQuotaAuthorize: vi.fn() })
    expect(screen.getByText('$37.50 of $50.00 granted')).toBeInTheDocument()
    expect(screen.getByText('Billing refresh failed')).toBeInTheDocument()
    expect(screen.getByText('Browser authorization expired; sign in again')).toBeInTheDocument()
    expect(screen.getByText('last known API credits')).toBeInTheDocument()
    expect(screen.getByText(/Credits expire.*Beijing time/)).toBeInTheDocument()
    expect(screen.getByText('Routing enabled')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Manage billing' })).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '75')
  })

  it('offers billing connection for an unconnected API account', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_snapshot: null, quota_authorized: false }, {}, { onQuotaAuthorize: vi.fn() })
    expect(screen.getByText('Balance not connected')).toBeInTheDocument()
    expect(screen.getByText('Billing refresh failed')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Connect billing' })).toBeInTheDocument()
  })

  it('does not derive a percentage without a known grant total', () => {
    renderTable({ ...baseAccount, provider: 'openai_compatible', credential_type: 'api_key', quota_provider: 'openai_api_credits', quota_authorized: true, quota_snapshot: { plan_type: 'openai_api_credits', balance: { remaining_usd: 37.5, used_usd: 0, granted_usd: 0, paid_available_usd: 0 } } })
    expect(screen.getByText('$37.50')).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
  })
})

it('labels Costs API estimates and reports the cost cutoff independently of refresh time', () => {
 renderTable({...baseAccount, provider:'openai_compatible',credential_type:'api_key',quota_provider:'openai_api_credits',quota_authorized:true,quota_authorization_method:'costs',quota_checked_at:new Date().toISOString(),quota_snapshot:{plan_type:'openai_api_credits',balance:{granted_usd:50,used_usd:12.5,remaining_usd:37.5,paid_available_usd:0,estimated:true,usage_through:1800172800}}}, {}, {onQuotaAuthorize:vi.fn()})
 expect(screen.getByText('estimated API credits remaining')).toBeInTheDocument()
 expect(screen.getByText(/Costs through.*Beijing time/)).toBeInTheDocument()
 expect(screen.queryByText(/Browser authorization expired/)).not.toBeInTheDocument()
})

it.each([false, true])('hides the previous Costs estimate after verification (verified: %s)', (verified) => {
  renderTable({
    ...baseAccount, status: 'exhausted', provider: 'openai_compatible', credential_type: 'api_key',
    quota_provider: 'openai_api_credits', quota_authorized: true,
    quota_snapshot: {
      plan_type: 'openai_api_credits',
      grant_depleted_at: verified ? 1800200000 : undefined,
      balance: { granted_usd: 50, used_usd: 12.5, remaining_usd: 37.5, paid_available_usd: 0, estimated: true },
    },
  })
  expect(screen.getByText(verified ? '0%' : 'API quota unavailable')).toBeInTheDocument()
  expect(screen.getByText(verified ? /Credit Grants verified/ : /Verify the balance in Credit Grants/)).toBeInTheDocument()
  if (verified) {
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '0')
    expect(screen.queryByText(/Previous Costs estimate/)).not.toBeInTheDocument()
  } else {
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
    expect(screen.getByText(/Previous Costs estimate: \$37\.50/)).toBeInTheDocument()
  }
  expect(screen.queryByText('estimated API credits remaining')).not.toBeInTheDocument()
})
