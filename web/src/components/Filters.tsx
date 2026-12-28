// SPDX-License-Identifier: AGPL-3.0-or-later
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { t } from '../text/index.ts'
import type { Option } from './Form.tsx'

const typingPause = 300 // milliseconds

/** A select that is not set shows everything, unless its `unset` text says otherwise. */
export type Filter =
  | { name: string; label: string; type: 'search' }
  | { name: string; label: string; type: 'day' }
  | { name: string; label: string; type: 'select'; options: Option[]; unset?: string }

/**
 * Keeps the values of a screen's filters in its address, so that they survive a reload and
 * can be shared. A filter that is not set is ''.
 */
export function useFilters<Name extends string>(names: readonly Name[]) {
  const [params, setParams] = useSearchParams()
  const values = Object.fromEntries(names.map((name) => [name, params.get(name) ?? ''])) as Record<Name, string>
  // The address changes before the screen is drawn again, and `params` is only what was drawn. So a
  // second change builds on the first one here, or it would undo it.
  const latest = useRef(params)
  useLayoutEffect(() => { latest.current = params }, [params])
  const set = useCallback((changes: Record<string, string>) => {
    const after = new URLSearchParams(latest.current)
    for (const [name, value] of Object.entries(changes)) {
      if (value) after.set(name, value)
      else after.delete(name)
    }
    latest.current = after
    setParams(after, { replace: true })
  }, [setParams])
  return [values, set] as const
}

interface Props {
  filters: Filter[]
  values: Record<string, string>
  onChange: (changes: Record<string, string>) => void
}

export function Filters({ filters, values, onChange }: Props) {
  const id = useId()
  const isSet = filters.some(({ name }) => values[name])
  return (
    <search className="filters" aria-label={t('filters.label')}>
      {filters.map((filter) => {
        const value = values[filter.name] ?? ''
        const change = (next: string) => onChange({ [filter.name]: next })
        return (
          <div className="field" key={filter.name}>
            <label htmlFor={`${id}-${filter.name}`}>{filter.label}</label>
            {filter.type === 'search' ? (
              <SearchInput id={`${id}-${filter.name}`} value={value} onChange={change} />
            ) : filter.type === 'day' ? (
              <DayInput id={`${id}-${filter.name}`} value={value} onChange={change} />
            ) : (
              <select id={`${id}-${filter.name}`} value={value} onChange={(event) => change(event.target.value)}>
                <option value="">{filter.unset ?? t('filters.all')}</option>
                {filter.options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
              </select>
            )}
          </div>
        )
      })}
      <button
        type="button" aria-disabled={!isSet}
        onClick={() => onChange(Object.fromEntries(filters.map(({ name }) => [name, ''])))}
      >
        {t('filters.clear')}
      </button>
    </search>
  )
}

/**
 * While someone types a date, browsers report an empty value and years such as 0002. So it keeps
 * what is typed until it is a usable date, or until the field loses focus.
 */
function DayInput({ id, value, onChange }: { id: string; value: string; onChange: (value: string) => void }) {
  const [draft, setDraft] = useState<string | null>(null)
  const isUsable = (day: string) => day >= '1900' && day.length === 10
  return (
    <input
      id={id} type="date" max="9999-12-31" value={draft ?? value} // the most that fits a year of 4 digits
      onChange={(event) => {
        setDraft(event.target.value)
        if (isUsable(event.target.value)) onChange(event.target.value)
      }}
      onBlur={() => {
        if (draft === '') onChange('')
        setDraft(null)
      }}
    />
  )
}

/** Waits for a pause in typing, so that not every letter asks the server. */
function SearchInput({ id, value, onChange }: { id: string; value: string; onChange: (value: string) => void }) {
  const [draft, setDraft] = useState<string | null>(null)
  useEffect(() => {
    if (draft === null) return
    const timer = setTimeout(() => {
      onChange(draft.trim())
      setDraft(null)
    }, typingPause)
    return () => clearTimeout(timer)
  }, [draft, onChange])
  return <input id={id} type="search" value={draft ?? value} onChange={(event) => setDraft(event.target.value)} />
}
