import { SelectMenu, type SelectMenuOption } from './SelectMenu'
import type { DefaultModel, ProviderModel } from '../types'

interface ModelEffortFieldsProps {
  idPrefix: string
  value: DefaultModel
  models: ProviderModel[]
  loading: boolean
  /** Label of the empty choice. Omit it when a model is required. */
  emptyLabel?: string
  onChange: (value: DefaultModel) => void
}

function preferredEffort(model: ProviderModel | undefined, current: string) {
  const efforts = model?.reasoning_efforts ?? []
  if (efforts.includes(current)) return current
  return efforts.includes('high') ? 'high' : efforts[0] ?? ''
}

function withCurrent(options: SelectMenuOption[], value: string) {
  return !value || options.some((option) => option.value === value) ? options : [{ value, label: value }, ...options]
}

export function describeDefaultModel(choice: DefaultModel | undefined) {
  return choice?.model ? `${choice.model} · ${choice.reasoning_effort}` : ''
}

export function ModelEffortFields({ idPrefix, value, models, loading, emptyLabel, onChange }: ModelEffortFieldsProps) {
  const selected = models.find((model) => model.id === value.model)
  const modelOptions = withCurrent(models.map((model) => ({ value: model.id, label: model.id })), value.model)
  if (emptyLabel) modelOptions.unshift({ value: '', label: emptyLabel })
  else if (!value.model) modelOptions.unshift({ value: '', label: loading ? 'Loading models…' : 'Choose a model', disabled: true })
  const effortOptions = withCurrent((selected?.reasoning_efforts ?? []).map((effort) => ({ value: effort, label: effort })), value.reasoning_effort)

  function changeModel(id: string) {
    if (!id) onChange({ model: '', reasoning_effort: '' })
    else onChange({ model: id, reasoning_effort: preferredEffort(models.find((model) => model.id === id), value.reasoning_effort) })
  }

  return <>
    <div className="field">
      <label htmlFor={`${idPrefix}-model`}>Model</label>
      <SelectMenu id={`${idPrefix}-model`} value={value.model} options={modelOptions} onChange={changeModel} />
    </div>
    {value.model ? <div className="field">
      <label htmlFor={`${idPrefix}-effort`}>Reasoning effort</label>
      <SelectMenu id={`${idPrefix}-effort`} value={value.reasoning_effort} options={effortOptions} onChange={(effort) => onChange({ ...value, reasoning_effort: effort })} />
    </div> : null}
  </>
}
