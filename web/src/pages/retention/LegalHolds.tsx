// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { listLegalHolds, placeLegalHold, releaseLegalHold, type LegalHold, type NewLegalHold } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Form, isFilled, SelectField, TextAreaField, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useList } from '../../components/Table.tsx'
import { usePeople, useVehicles } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { dateTime, shortDay } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { retentionKey } from './retention.ts'

const maxReason = 2000

function days({ from_day: from, to_day: to }: LegalHold): string {
  if (from && to) return t('legal_holds.range', { from: shortDay(from), to: shortDay(to) })
  if (from) return t('legal_holds.from', { day: shortDay(from) })
  return to ? t('legal_holds.until', { day: shortDay(to) }) : t('legal_holds.every_day')
}

/** Every legal hold, also those that were released. */
export default function LegalHolds() {
  const [open, setOpen] = useState<'place' | LegalHold | null>(null)
  const vehicles = useVehicles()
  const people = usePeople()
  const list = useList([...retentionKey, 'legal-holds'], (cursor) => call(listLegalHolds({ cursor })))
  const by = (id: string, time: string) => t('legal_holds.by', {
    name: people.data?.find((person) => person.id === id)?.name ?? t('legal_holds.someone'), time: dateTime(time),
  })
  return (
    <section>
      <div className="page-head">
        <h2>{t('legal_holds.title')}</h2>
        <button type="button" onClick={() => setOpen('place')}>{t('legal_holds.place')}</button>
      </div>
      <p className="hint table-hint">{t('legal_holds.text')}</p>
      <Table
        caption={t('legal_holds.title')} list={list}
        empty={<EmptyState title={t('legal_holds.empty')}>{t('legal_holds.empty_text')}</EmptyState>}
        columns={[
          { header: t('legal_holds.reason'), cell: (hold) => <span className="long">{hold.reason}</span> },
          {
            header: t('legal_holds.vehicle'),
            cell: ({ vehicle_id: id }) => (id ? vehicles.data?.find((vehicle) => vehicle.id === id)?.unit_number : t('legal_holds.every_vehicle')),
          },
          { header: t('legal_holds.days'), cell: days },
          { header: t('legal_holds.placed'), cell: (hold) => by(hold.placed_by, hold.placed_at) },
          {
            header: t('legal_holds.released'),
            cell: ({ released_by: id, released_at: time, release_reason: reason }) => (
              id && time ? <span className="long">{by(id, time)}<br />{reason}</span> : t('legal_holds.active')),
          },
          {
            header: t('table.actions'),
            cell: (hold) => !hold.released_at && (
              <button type="button" aria-label={t('legal_holds.release_named', { reason: hold.reason })} onClick={() => setOpen(hold)}>{t('legal_holds.release')}</button>
            ),
          },
        ]}
      />
      {open === 'place' && <PlaceDialog onClose={() => setOpen(null)} />}
      {open && open !== 'place' && <ReleaseDialog hold={open} onClose={() => setOpen(null)} />}
    </section>
  )
}

const everyVehicle = 'all'

interface Values {
  vehicle: string
  from: string
  to: string
  reason: string
}

function PlaceDialog({ onClose }: { onClose: () => void }) {
  const notify = useNotify()
  const vehicles = useVehicles()
  const { register, handleSubmit, formState: { errors } } = useForm<Values>({ defaultValues: { vehicle: '', from: '', to: '', reason: '' } })
  const save = useSave({
    save: (hold: NewLegalHold) => call(placeLegalHold(hold)),
    refresh: retentionKey,
    onSaved: () => notify({ tone: 'success', text: t('legal_holds.placed_done') }),
  })
  const submit = handleSubmit(({ vehicle, from, to, reason }) => save.mutate({
    reason: reason.trim(),
    ...(vehicle !== everyVehicle && { vehicle_id: vehicle }),
    ...(from && { from_day: from }),
    ...(to && { to_day: to }),
  }, { onSuccess: onClose }))
  const options = (vehicles.data ?? []).map(({ id, unit_number: unit, status }) => ({
    value: id, label: status === 'retired' ? t('legal_holds.retired', { unit }) : unit,
  }))
  return (
    <Dialog title={t('legal_holds.place_title')} onClose={onClose}>
      <Form
        onSubmit={submit} submit={t('legal_holds.place')} busy={save.isPending} error={save.error ?? vehicles.error}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p className="hint">{t('legal_holds.place_text')}</p>
        <SelectField
          label={t('legal_holds.vehicle')} options={[{ value: everyVehicle, label: t('legal_holds.every_vehicle') }, ...options]} error={errors.vehicle?.message}
          {...register('vehicle', { required: t('form.choose') })}
        />
        <TextField label={t('legal_holds.from_day')} type="date" {...register('from')} />
        <TextField
          label={t('legal_holds.to_day')} type="date" error={errors.to?.message}
          {...register('to', {
            validate: (to, { vehicle, from }) => {
              if (vehicle === everyVehicle && !from && !to) return t('legal_holds.needs_limit')
              return !from || !to || from <= to || t('legal_holds.days_invalid')
            },
          })}
        />
        <TextAreaField label={t('legal_holds.reason')} maxLength={maxReason} error={errors.reason?.message} {...register('reason', { validate: isFilled })} />
      </Form>
    </Dialog>
  )
}

function ReleaseDialog({ hold, onClose }: { hold: LegalHold; onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { reason: '' } })
  const save = useSave({
    save: (reason: string) => call(releaseLegalHold(hold.id, { reason })),
    refresh: retentionKey,
    onSaved: () => notify({ tone: 'success', text: t('legal_holds.released_done') }),
  })
  return (
    <Dialog title={t('legal_holds.release_title')} onClose={onClose}>
      <Form
        onSubmit={handleSubmit(({ reason }) => save.mutate(reason.trim(), { onSuccess: onClose }))}
        submit={t('legal_holds.release')} busy={save.isPending} error={save.error}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t('legal_holds.release_text')}</p>
        <TextAreaField label={t('legal_holds.release_reason')} maxLength={maxReason} error={errors.reason?.message} {...register('reason', { validate: isFilled })} />
      </Form>
    </Dialog>
  )
}
