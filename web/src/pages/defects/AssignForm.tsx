// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { assignDefect, type Defect, type Person } from '../../api/client.gen.ts'
import { call, errorText } from '../../api/errors.ts'
import { CheckboxField, SelectField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { vehiclesKey } from '../../lists.ts'
import { t } from '../../text/index.ts'
import { defectsKey, isOutdated } from './defects.ts'

const nobody = 'nobody'

interface Props {
  /** Those that are selected. */
  defects: Defect[]
  people: Person[]
  /** Whether every defect on the page is selected. */
  all: boolean
  onAll: (on: boolean) => void
  onAssigned: (ids: string[]) => void
}

/** Assigns the selected defects to one person, or to nobody. */
export default function AssignForm({ defects, people, all, onAll, onAssigned }: Props) {
  const client = useQueryClient()
  const notify = useNotify()
  const [to, setTo] = useState('')
  const [missing, setMissing] = useState<{ defects?: string; to?: string }>({})
  const assign = useMutation({
    // One after the other, so that a defect that someone else just changed does not stop the rest.
    mutationFn: async ({ defects: chosen, to: assignee }: { defects: Defect[]; to: string }) => {
      const assigned: string[] = []
      let outdated = 0
      let error: unknown
      for (const { id, revision } of chosen) {
        try {
          await call(assignDefect(id, { revision, assignee_id: assignee === nobody ? undefined : assignee }))
          assigned.push(id)
        } catch (reason) {
          if (!isOutdated(reason)) {
            error = reason // the rest would most likely fail too
            break
          }
          outdated++
        }
      }
      return { assigned, outdated, error }
    },
    // These also run if the user has left the screen by then.
    onSuccess: async ({ assigned, outdated, error }, { to: assignee }) => {
      // What someone else changed can also have changed the status of the vehicle.
      if (outdated > 0) void client.invalidateQueries({ queryKey: vehiclesKey })
      await client.invalidateQueries({ queryKey: defectsKey })
      onAssigned(assigned)
      if (assigned.length > 0) {
        const name = people.find(({ id }) => id === assignee)?.name
        notify({ tone: 'success', text: t(name ? 'defects.assign.done' : 'defects.assign.done_nobody', { count: assigned.length, name }) })
      }
      if (outdated > 0) notify({ tone: 'error', text: t('defects.assign.outdated', { count: outdated }) })
      if (error) notify({ tone: 'error', text: t('defects.assign.failed', { reason: errorText(error) }) })
    },
  })

  const submit = () => {
    if (assign.isPending) return
    const now = {
      defects: defects.length === 0 ? t('defects.assign.none') : undefined,
      to: to ? undefined : t('defects.assign.no_one'),
    }
    setMissing(now)
    if (!now.defects && !now.to) assign.mutate({ defects, to })
  }
  const options = [
    ...people.filter(({ active, roles }) => active && roles.some((role) => role !== 'driver')).map(({ id, name }) => ({ value: id, label: name })),
    { value: nobody, label: t('defect.nobody') },
  ]
  return (
    <form className="assign" aria-label={t('defects.assign.title')} noValidate onSubmit={(event) => { event.preventDefault(); submit() }}>
      <CheckboxField
        label={t('defects.assign.all')} checked={all} error={defects.length === 0 ? missing.defects : undefined}
        onChange={(event) => onAll(event.target.checked)}
      />
      <SelectField
        label={t('defects.assign.to')} options={options} value={to} error={to ? undefined : missing.to}
        onChange={(event) => setTo(event.target.value)}
      />
      <button type="submit" aria-disabled={assign.isPending}>{t('defects.assign.submit', { count: defects.length })}</button>
    </form>
  )
}
