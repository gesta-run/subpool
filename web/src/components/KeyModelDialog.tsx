import { useState } from 'react'
import { errorMessage, request } from '../api'
import { useModelCatalog } from '../hooks/useModelCatalog'
import type { APIKeyRecord, DefaultModel, Pool } from '../types'
import { Modal } from './Modal'
import { ModelEffortFields } from './ModelEffortFields'
import { Spinner } from './Spinner'

export function KeyModelDialog({ apiKey, pool, onClose, onSaved }: { apiKey: APIKeyRecord; pool?: Pool; onClose: () => void; onSaved: () => Promise<void> }) {
  const catalog = useModelCatalog(pool?.accounts?.filter((account) => account.enabled !== false).map((account) => account.provider_account_id))
  const [choice, setChoice] = useState<DefaultModel>(apiKey.default_model ?? { model: '', reasoning_effort: '' })
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  async function save() {
    setSaving(true)
    setError('')
    try {
      await request(`/api/v1/api-keys/${apiKey.id}/default-model`, { method: 'PUT', body: JSON.stringify(choice) })
      await onSaved()
      onClose()
    } catch (caught) {
      setError(errorMessage(caught))
      setSaving(false)
    }
  }

  return <Modal title={`Default model for ${apiKey.employee_name}`} description="Applies only when this key sends “default” as the model. Requests that name a model are not affected." onClose={onClose}>
    <div className="form-stack">
      <ModelEffortFields idPrefix="key-default" value={choice} models={catalog.models} loading={catalog.loading} emptyLabel="Follow global default" onChange={setChoice} />
      {catalog.loading ? <p role="status"><Spinner /> Loading models…</p> : null}
      {catalog.error ? <div className="inline-alert" role="alert"><span>Models unavailable: {catalog.error}</span> <button className="text-button" type="button" onClick={() => void catalog.reload()}>Try again</button></div> : null}
      {error ? <div className="inline-alert" role="alert">{error}</div> : null}
      <div className="form-actions"><button className="button button--secondary" type="button" onClick={onClose}>Cancel</button><button className="button button--primary" type="button" disabled={saving} onClick={() => void save()}>{saving ? <><Spinner /> Saving…</> : 'Save'}</button></div>
    </div>
  </Modal>
}
