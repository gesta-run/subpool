import { type FormEvent, useState } from 'react'
import { errorMessage, request } from '../api'
import { useModelCatalog } from '../hooks/useModelCatalog'
import type { DefaultModel } from '../types'
import { ModelEffortFields } from './ModelEffortFields'
import { Spinner } from './Spinner'

export function DefaultModelPanel({ initial }: { initial: DefaultModel }) {
  const catalog = useModelCatalog()
  const [choice, setChoice] = useState(initial)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState('')

  async function save(event: FormEvent) {
    event.preventDefault()
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      setChoice(await request<DefaultModel>('/api/v1/settings/default-model', { method: 'PUT', signal: AbortSignal.timeout(15_000), body: JSON.stringify(choice) }))
      setSaved(true)
    } catch (caught) {
      setError(errorMessage(caught))
    } finally {
      setSaving(false)
    }
  }

  return <form className="settings-panel form-stack" noValidate onSubmit={(event) => void save(event)}>
    <fieldset className="settings-section" disabled={saving}>
      <legend>Default model</legend>
      <p>Used by every request that sends <code>default</code> as its model. Changes apply to the next request. An API key can override this on the API keys page.</p>
      <ModelEffortFields idPrefix="default" value={choice} models={catalog.models} loading={catalog.loading} onChange={(value) => { setChoice(value); setSaved(false) }} />
    </fieldset>
    {catalog.error ? <div className="inline-alert" role="alert"><span>Models unavailable: {catalog.error}</span> <button className="text-button" type="button" onClick={() => void catalog.reload()}>Try again</button></div> : null}
    {error ? <div className="inline-alert" role="alert">{error}</div> : null}
    {saved ? <p className="save-confirmation" role="status">Default model saved.</p> : null}
    <div className="form-actions"><button className="button button--primary" type="submit" disabled={saving || !choice.model || !choice.reasoning_effort}>{saving ? <><Spinner /> Saving…</> : 'Save default model'}</button></div>
  </form>
}
