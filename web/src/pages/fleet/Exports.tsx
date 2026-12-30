// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { createExport, ExportFormat, ExportStatus, getDownloadExportUrl, listExports, type Export, type Vehicle } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Form, isFilled, RadioGroup, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { limit, readAll, usePeople } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { dateTime, shortDay } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { nameOf } from './Vehicles.tsx'

const lookAgain = 2_000 // milliseconds, while the server makes a file
const maxDays = 366
const day = 86_400_000

const keyOf = (vehicle: Vehicle) => ['exports', vehicle.id]

/** Files with the inspections of a vehicle, which the server makes in the background. */
export default function Exports({ vehicle }: { vehicle: Vehicle }) {
  const people = usePeople()
  const [isOpen, setOpen] = useState(false)
  const exports = useQuery({
    queryKey: keyOf(vehicle),
    queryFn: () => readAll((cursor) => call(listExports({ vehicle_id: vehicle.id, limit, cursor }))),
    refetchInterval: ({ state }) => state.data?.some(({ status }) => status === ExportStatus.pending) && lookAgain,
  })
  const list = useLocalList(exports, {}, () => true)
  return (
    <section>
      <h2>{t('exports.title')}</h2>
      <p className="hint table-hint">{t('exports.text')}</p>
      <p className="table-hint"><button type="button" onClick={() => setOpen(true)}>{t('exports.create')}</button></p>
      <Table
        caption={t('exports.title')} list={list}
        empty={<EmptyState title={t('exports.empty')}>{t('exports.empty_text')}</EmptyState>}
        columns={[
          { header: t('exports.days'), cell: daysOf },
          { header: t('exports.file'), cell: (row) => <File row={row} /> },
          { header: t('exports.count'), numeric: true, cell: ({ inspections }) => inspections },
          { header: t('exports.expires'), cell: ({ status, expires_at: end }) => status === ExportStatus.ready && end && dateTime(end) },
          {
            header: t('exports.requested'),
            cell: (row) => t('holds.by', { name: nameOf(people.data, row.requested_by) ?? t('holds.someone'), time: dateTime(row.requested_at) }),
          },
        ]}
      />
      {isOpen && <ExportDialog vehicle={vehicle} onClose={() => setOpen(false)} />}
    </section>
  )
}

const daysOf = ({ from_day: from, to_day: to }: Export) => t('exports.range', { from: shortDay(from), to: shortDay(to) })

function File({ row }: { row: Export }) {
  const format = t(`exports.formats.${row.format}`)
  if (row.status !== ExportStatus.ready) {
    return (
      <>
        <StatusBadge kind="export" value={row.status} /> {format}
        {row.status === ExportStatus.failed && <p className="hint">{t('exports.failed_text')}</p>}
      </>
    )
  }
  return (
    <a href={getDownloadExportUrl(row.id)} download aria-label={t('exports.download_label', { format, days: daysOf(row) })}>
      {t('exports.download', { format })}
    </a>
  )
}

/** Returns the calendar day in the browser's time zone, some days before today. */
function daysAgo(count: number): string {
  const now = new Date()
  return new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate() - count)).toISOString().slice(0, 10)
}

function ExportDialog({ vehicle, onClose }: { vehicle: Vehicle; onClose: () => void }) {
  const notify = useNotify()
  const unit = vehicle.unit_number
  const { register, handleSubmit, formState: { errors } } = useForm({
    defaultValues: { from_day: daysAgo(30), to_day: daysAgo(0), format: ExportFormat.pdf as ExportFormat },
  })
  const save = useSave({
    save: (values: { from_day: string; to_day: string; format: ExportFormat }) => call(createExport({ vehicle_id: vehicle.id, ...values })),
    refresh: keyOf(vehicle),
    onSaved: () => notify({ tone: 'success', text: t('exports.created', { unit }) }),
  })
  const isInOrder = (to: string, { from_day: from }: { from_day: string }) => {
    const days = (Date.parse(to) - Date.parse(from)) / day + 1
    if (days < 1) return t('exports.order')
    return !(days > maxDays) || t('exports.too_long')
  }
  return (
    <Dialog title={t('exports.create_title', { unit })} onClose={onClose}>
      <Form
        submit={t('exports.create')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t('exports.create_text')}</p>
        <TextField type="date" label={t('exports.from')} hint={t('exports.days_hint')} error={errors.from_day?.message} {...register('from_day', { validate: isFilled })} />
        <TextField type="date" label={t('exports.to')} error={errors.to_day?.message} {...register('to_day', { validate: { isFilled, isInOrder } })} />
        <RadioGroup
          label={t('exports.format')} {...register('format')}
          options={Object.values(ExportFormat).map((value) => ({ value, label: t(`exports.format_choices.${value}`) }))}
        />
      </Form>
    </Dialog>
  )
}
