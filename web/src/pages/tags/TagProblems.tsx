// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { Link } from 'react-router'
import { closeTagRepairTask, listUnverifiedZones, NoScanReason, type TagRepairTask, type Vehicle, type VehicleZone } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { Form, isFilled, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { contains, limit, readAll, siteOptions, tagsKey, useSites, useTagRepairTasks, useVehicles, useVehicleZones } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import Photos from '../inspections/Photos.tsx'
import { AssignDialog } from './dialogs.tsx'

const unverified = 'unverified' // the tab in the address

/** The tags that drivers could not scan, and how often the zones of each vehicle were not verified. */
export default function TagProblems() {
  const [{ tab }] = useFilters(['tab'])
  const tasks = useTagRepairTasks()
  const isOpen = tab !== unverified
  return (
    <Page title={t('tag_problems.title')} actions={<Link className="button" to="/tags">{t('tag_problems.back')}</Link>}>
      <nav className="tabs" aria-label={t('tag_problems.tabs')}>
        <Link to={{ search: '' }} aria-current={isOpen ? 'page' : undefined}>
          {tasks.data ? t('tag_problems.open_count', { count: tasks.data.length }) : t('tag_problems.open')}
        </Link>
        <Link to={{ search: `tab=${unverified}` }} aria-current={isOpen ? undefined : 'page'}>{t('tag_problems.unverified')}</Link>
      </nav>
      {isOpen ? <OpenTasks /> : <UnverifiedZones />}
    </Page>
  )
}

interface Query<T> {
  data?: T
  error: Error | null
  isError: boolean
  refetch: () => unknown
}

/** One list made from several, once all of them are there. */
function together<T>(data: T[] | undefined, queries: Query<unknown>[]) {
  return {
    data,
    error: queries.find((query) => query.error)?.error ?? null,
    refetch: () => Promise.all(queries.filter((query) => query.isError).map((query) => query.refetch())),
  }
}

function useVehicleFilters() {
  const [filters, setFilters] = useFilters(['q', 'site'])
  const vehicles = useVehicles()
  const sites = useSites()
  return {
    filters, setFilters, vehicles, sites,
    siteOf: (vehicle: Vehicle) => sites.data?.find(({ id }) => id === vehicle.site_id),
  }
}

interface Task {
  id: string
  task: TagRepairTask
  vehicle: Vehicle
}

const day = 24 * 60 * 60_000 // milliseconds

function daysSince(time: string, now = Date.now()): number {
  return Math.max(0, Math.floor((now - Date.parse(time)) / day))
}

function OpenTasks() {
  const isAdmin = useIsAdmin()
  const [open, setOpen] = useState<{ row: Task; zone?: VehicleZone } | null>(null) // with a zone, to give it a tag
  const { filters, setFilters, vehicles, sites, siteOf } = useVehicleFilters()
  const tasks = useTagRepairTasks()
  const zones = useVehicleZones()
  const rows = tasks.data && vehicles.data && sites.data && zones.data && tasks.data.flatMap((task): Task[] => {
    const vehicle = vehicles.data.find(({ id }) => id === task.vehicle_id)
    return vehicle ? [{ id: task.id, task, vehicle }] : []
  })
  const list = useLocalList(together(rows, [tasks, vehicles, sites, zones]), filters, ({ task, vehicle }) =>
    contains(filters.q, vehicle.unit_number, task.zone_name) && (!filters.site || vehicle.site_id === filters.site))
  const namesOf = ({ task, vehicle }: Task) => ({ unit: vehicle.unit_number, zone: task.zone_name })
  const zoneOf = ({ task }: Task) => zones.data?.find((entry) => entry.vehicle_id === task.vehicle_id)
    ?.zones.find((zone) => zone.zone_id === task.zone_id && zone.in_use)

  return (
    <>
      <p className="note">{t('tag_problems.intro')}</p>
      <Filters
        filters={[
          { name: 'q', label: t('tag_problems.search'), type: 'search' },
          { name: 'site', label: t('vehicles.site'), type: 'select', options: siteOptions(sites.data) },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('tag_problems.open')} list={list}
        empty={rows?.length === 0 && <EmptyState title={t('tag_problems.empty')}>{t('tag_problems.empty_text')}</EmptyState>}
        columns={[
          { header: t('tag_problems.vehicle'), cell: ({ vehicle }) => vehicle.unit_number },
          { header: t('tags.zone'), cell: ({ task }) => task.zone_name },
          {
            header: t('tag_problems.photo'),
            cell: (row) => (row.task.photo_ids.length > 0
              ? <Photos ids={row.task.photo_ids} what={t('tag_problems.photo_of', namesOf(row))} />
              : t('tag_problems.no_photo')),
          },
          {
            header: t('tag_problems.problem'),
            cell: (row) => (
              <>
                {t(row.task.last_reason === NoScanReason.tag_missing ? 'tag_problems.reason.tag_missing' : 'tag_problems.reason.tag_unreadable')}
                <p>
                  <Link to={`/inspections/${row.task.last_inspection_id}`} aria-label={t('tag_problems.inspection_named', namesOf(row))}>
                    {t('tag_problems.inspection')}
                  </Link>
                </p>
              </>
            ),
          },
          {
            header: t('tag_problems.age'),
            cell: ({ task, vehicle }) => (
              <>
                {t('tag_problems.days', { count: daysSince(task.first_reported_at) })}
                <p className="hint">{siteTime(task.first_reported_at, siteOf(vehicle)?.time_zone ?? 'UTC')}</p>
              </>
            ),
          },
          { header: t('tag_problems.reports'), numeric: true, cell: ({ task }) => task.report_count },
          {
            header: t('table.actions'),
            cell: (row) => {
              const zone = zoneOf(row)
              return (
                <div className="buttons">
                  {isAdmin && zone && (
                    <button
                      type="button" aria-label={t(zone.tag ? 'tags.replace_named' : 'tags.assign_named', namesOf(row))}
                      onClick={() => setOpen({ row, zone })}
                    >
                      {t(zone.tag ? 'tags.replace' : 'tags.assign')}
                    </button>
                  )}
                  <button type="button" aria-label={t('tag_problems.close_named', namesOf(row))} onClick={() => setOpen({ row })}>
                    {t('tag_problems.close')}
                  </button>
                </div>
              )
            },
          },
        ]}
      />
      {open?.zone && <AssignDialog vehicle={open.row.vehicle} zone={open.zone} onClose={() => setOpen(null)} />}
      {open && !open.zone && <CloseDialog task={open.row.task} names={namesOf(open.row)} onClose={() => setOpen(null)} />}
    </>
  )
}

function CloseDialog({ task, names, onClose }: { task: TagRepairTask; names: { unit: string; zone: string }; onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { reason: '' } })
  const save = useSave({
    save: (values: { reason: string }) => call(closeTagRepairTask(task.id, values)),
    refresh: tagsKey,
    onSaved: () => notify({ tone: 'success', text: t('tag_problems.closed', names) }),
  })
  return (
    <Dialog title={t('tag_problems.close_named', names)} onClose={onClose}>
      <Form
        submit={t('tag_problems.close')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t('tag_problems.close_text')}</p>
        <TextField
          label={t('tags.reason')} hint={t('tag_problems.close_hint')} maxLength={200}
          error={errors.reason?.message} {...register('reason', { validate: isFilled })}
        />
      </Form>
    </Dialog>
  )
}

const percent = new Intl.NumberFormat('en', { style: 'percent', maximumFractionDigits: 0 })

/** Vehicles, never drivers, with the largest share first. */
function UnverifiedZones() {
  const { filters, setFilters, vehicles, sites, siteOf } = useVehicleFilters()
  const counts = useQuery({
    queryKey: [...tagsKey, 'unverified'], queryFn: () => readAll((cursor) => call(listUnverifiedZones({ limit, cursor }))),
  })
  const rows = counts.data && vehicles.data && sites.data && counts.data.flatMap((count) => {
    const vehicle = vehicles.data.find(({ id }) => id === count.vehicle_id)
    return vehicle ? [{ id: vehicle.id, vehicle, zones: count.zone_count, unverified: count.unverified_count, share: count.unverified_count / count.zone_count }] : []
  }).sort((a, b) => b.share - a.share || b.unverified - a.unverified)
  const list = useLocalList(together(rows, [counts, vehicles, sites]), filters, ({ vehicle }) =>
    contains(filters.q, vehicle.unit_number) && (!filters.site || vehicle.site_id === filters.site))
  return (
    <>
      <p className="note">{t('tag_problems.unverified_intro')}</p>
      <Filters
        filters={[
          { name: 'q', label: t('vehicles.unit_number'), type: 'search' },
          { name: 'site', label: t('vehicles.site'), type: 'select', options: siteOptions(sites.data) },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('tag_problems.unverified')} list={list}
        empty={rows?.length === 0 && <EmptyState title={t('tag_problems.unverified_empty')}>{t('tag_problems.unverified_empty_text')}</EmptyState>}
        columns={[
          { header: t('tag_problems.vehicle'), cell: ({ vehicle }) => <Link to={`/vehicles/${vehicle.id}`}>{vehicle.unit_number}</Link> },
          { header: t('vehicles.site'), cell: ({ vehicle }) => siteOf(vehicle)?.name },
          { header: t('tag_problems.zones'), numeric: true, cell: (row) => row.zones },
          { header: t('tag_problems.unverified_zones'), numeric: true, cell: (row) => row.unverified },
          { header: t('tag_problems.share'), numeric: true, cell: (row) => percent.format(row.share) },
        ]}
      />
    </>
  )
}
