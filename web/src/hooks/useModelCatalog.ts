import { useCallback, useEffect, useState } from 'react'
import { collection, errorMessage, request } from '../api'
import type { ProviderAccount, ProviderModel } from '../types'

// API-key accounts do not report reasoning efforts, so only subscriptions can
// describe a complete model and effort choice.
function reportsEfforts(account: ProviderAccount) {
  return account.credential_type !== 'api_key' && account.status !== 'disabled' && account.status !== 'auth_failed'
}

async function loadCatalog(accountIDs?: string[]): Promise<ProviderModel[]> {
  const accounts = collection<ProviderAccount>(await request<unknown>('/api/v1/provider-accounts'), ['provider_accounts', 'accounts'])
    .filter((account) => reportsEfforts(account) && (!accountIDs || accountIDs.includes(account.id)))
    .sort((left, right) => Number(right.provider === 'codex') - Number(left.provider === 'codex'))
  if (accounts.length === 0) return []
  const results = await Promise.allSettled(accounts.map((account) => request<ProviderModel[]>(`/api/v1/provider-accounts/${account.id}/models`)))
  const models = new Map<string, ProviderModel>()
  for (const result of results) {
    if (result.status !== 'fulfilled') continue
    for (const model of result.value ?? []) {
      if (model.reasoning_efforts?.length && !models.has(model.id)) models.set(model.id, model)
    }
  }
  const failure = results.find((result) => result.status === 'rejected')
  if (models.size === 0 && failure?.status === 'rejected') throw failure.reason
  return Array.from(models.values())
}

/** Models that can be chosen together with a reasoning effort, optionally limited to some accounts. */
export function useModelCatalog(accountIDs?: string[]) {
  const [models, setModels] = useState<ProviderModel[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const scope = accountIDs?.join(',')

  const reload = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setModels(await loadCatalog(scope === undefined ? undefined : scope.split(',')))
    } catch (caught) {
      setError(errorMessage(caught))
    } finally {
      setLoading(false)
    }
  }, [scope])

  useEffect(() => { void reload() }, [reload])

  return { models, loading, error, reload }
}
