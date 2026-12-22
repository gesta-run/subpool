import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { APIKeysPage } from './APIKeysPage'
import { SettingsPage } from './SettingsPage'

const MiB = 1024 * 1024
const accounts = [
  { id: 'account-1', provider: 'codex', credential_type: 'subscription', display_name: 'Example', status: 'active' },
  { id: 'account-2', provider: 'openai_compatible', credential_type: 'api_key', display_name: 'Example API', status: 'active' },
]
const models = [
  { id: 'model-a', reasoning_efforts: ['low', 'medium', 'high'] },
  { id: 'model-b', reasoning_efforts: ['low', 'medium'] },
  { id: 'model-without-effort' },
]
let key: Record<string, unknown>

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

function putBody(path: string) {
  const call = vi.mocked(fetch).mock.calls.find(([input, init]) => String(input) === path && init?.method === 'PUT')
  return call ? JSON.parse(String(call[1]?.body)) : undefined
}

async function choose(name: string, option: string) {
  const user = userEvent.setup()
  await user.click(screen.getByLabelText(name))
  await user.click(await screen.findByRole('option', { name: option }))
}

describe('Default model', () => {
  beforeEach(() => {
    key = { id: 'key-1', pool_id: 'pool-1', employee_id: 'employee-1', employee_name: 'Example service', key_hint: '1234', created_at: '2026-09-01T00:00:00Z', default_model: { model: '', reasoning_effort: '' } }
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      if (init?.method === 'PUT') {
        const choice = JSON.parse(String(init.body))
        if (path.startsWith('/api/v1/api-keys/')) key = { ...key, default_model: choice }
        return json(choice)
      }
      if (path === '/api/v1/settings') return json({ default_model: { model: 'model-a', reasoning_effort: 'high' }, max_api_keys_per_account: 3, max_request_body_bytes: 256 * MiB, max_inflight_request_body_bytes: 1024 * MiB })
      if (path === '/api/v1/provider-accounts') return json({ data: accounts })
      if (path === '/api/v1/provider-accounts/account-1/models') return json({ data: models })
      if (path === '/api/v1/pools') return json({ data: [{ id: 'pool-1', name: 'Example pool', provider: 'codex', accounts: [{ provider_account_id: 'account-1', enabled: true }] }] })
      if (path === '/api/v1/api-keys') return json({ data: [key] })
      return json({ message: `unexpected ${path}` }, 500)
    }))
  })

  it('saves the global model with an effort it supports', async () => {
    render(<SettingsPage />)
    await waitFor(() => expect(screen.getByLabelText('Model')).toHaveTextContent('model-a'))
    await userEvent.click(screen.getByLabelText('Model'))
    expect(await screen.findByRole('option', { name: 'model-b' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'model-without-effort' })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('option', { name: 'model-b' }))
    expect(screen.getByLabelText('Reasoning effort')).toHaveTextContent('low')
    await choose('Reasoning effort', 'medium')
    await userEvent.click(screen.getByRole('button', { name: 'Save default model' }))
    expect(await screen.findByText('Default model saved.')).toBeInTheDocument()
    expect(putBody('/api/v1/settings/default-model')).toEqual({ model: 'model-b', reasoning_effort: 'medium' })
  })

  it('overrides and clears the model of one API key', async () => {
    render(<APIKeysPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Change default model for Example service' }))
    let dialog = within(await screen.findByRole('dialog'))
    expect(dialog.getByLabelText('Model')).toHaveTextContent('Follow global default')
    expect(dialog.queryByLabelText('Reasoning effort')).not.toBeInTheDocument()
    await waitFor(() => expect(dialog.queryByText('Loading models…')).not.toBeInTheDocument())
    await choose('Model', 'model-a')
    await choose('Reasoning effort', 'low')
    await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
    const edit = await screen.findByText('model-a · low')
    expect(putBody('/api/v1/api-keys/key-1/default-model')).toEqual({ model: 'model-a', reasoning_effort: 'low' })

    await userEvent.click(edit)
    dialog = within(await screen.findByRole('dialog'))
    await choose('Model', 'Follow global default')
    await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Global default')).toBeInTheDocument()
    expect(key.default_model).toEqual({ model: '', reasoning_effort: '' })
  })
})
