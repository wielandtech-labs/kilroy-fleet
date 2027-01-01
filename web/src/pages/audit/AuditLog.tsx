// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import { AuditAction, listAuditEntries, type AuditEntry, type ListAuditEntriesParams } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import type { Option } from '../../components/Form.tsx'
import { Table, useList, type Column } from '../../components/Table.tsx'
import { siteOptions, usePeople, useSites, useVehicles, useVehicleTypes, useVehicleZones } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { details, recordPath, subject, type Lookups } from './details.ts'

const names = ['from', 'to', 'who', 'action', 'record'] as const
const machines = ['command_line', 'system'] as const // who did something without being a user

const actionText = (action: AuditAction) => t(`audit.action.${action}`)
const actions = Object.values(AuditAction)
  .map((value) => ({ value, label: actionText(value) }))
  .sort((a, b) => a.label.localeCompare(b.label, 'en'))

/** Who did what, the latest first. Nobody can change it, so there is nothing to do here but read. */
export default function AuditLog() {
  const [filters, setFilters] = useFilters(names)
  const people = usePeople()
  const vehicles = useVehicles()
  const sites = useSites()
  const types = useVehicleTypes()
  const zones = useVehicleZones()
  const log = useList(['audit-log', filters], (cursor) => call(listAuditEntries(toParams(filters, cursor))))

  const queries = [people, vehicles, sites, types, zones] // the entries only have IDs
  const isReady = queries.every((query) => query.data)
  const lookups: Lookups = {
    people: people.data ?? [], vehicles: vehicles.data ?? [], sites: sites.data ?? [], types: types.data ?? [], zones: zones.data ?? [],
  }
  const list = {
    ...log,
    rows: isReady ? log.rows : undefined,
    error: log.error ?? queries.find((query) => query.error)?.error ?? null,
    retry: () => {
      if (log.error) log.retry()
      for (const query of queries) if (query.isError) void query.refetch()
    },
  }

  const personOptions = lookups.people.map(({ id, name, active }) => ({ value: id, label: active ? name : t('inspections.driver_deactivated', { name }) }))
  const recordOptions: Option[] = [
    ...personOptions.map(({ value, label }) => ({ value, label: t('audit.record_person', { name: label }) })),
    ...lookups.vehicles.map(({ id, unit_number: unit }) => ({ value: id, label: t('audit.record_vehicle', { unit }) })),
    ...siteOptions(sites.data).map(({ value, label }) => ({ value, label: t('audit.record_site', { name: label }) })),
  ]
  // Any other record gets here from a row.
  if (filters.record && !recordOptions.some(({ value }) => value === filters.record)) {
    recordOptions.unshift({ value: filters.record, label: t('audit.record_chosen') })
  }

  const columns: Column<AuditEntry>[] = [
    { header: t('audit.at'), cell: (entry) => dateTime(entry.at) },
    { header: t('audit.who'), cell: (entry) => actorName(entry, lookups) },
    { header: t('audit.what'), cell: (entry) => <span className="long">{actionText(entry.action)}</span> },
    {
      header: t('audit.record'),
      cell: (entry) => {
        const name = subject(entry, lookups)
        const kind = t(`audit.kind.${entry.record_kind}`)
        const path = recordPath(entry)
        const full = name ? t('audit.record_named', { kind, name }) : kind
        return (
          <>
            {path ? <Link to={path}>{full}</Link> : full}
            {filters.record !== entry.record_id && (
              <p className="hint">
                <Link to={{ search: `record=${entry.record_id}` }} aria-label={t('audit.only_named', { record: full })}>{t('audit.only')}</Link>
              </p>
            )}
          </>
        )
      },
    },
    {
      header: t('audit.details'),
      cell: (entry) => (
        <ul className="long">
          {details(entry, lookups).map(({ label, text }, i) => (
            // oxlint-disable-next-line react/no-array-index-key -- the rows of an entry never change
            <li key={i}>{t('audit.detail', { label, text })}</li>
          ))}
        </ul>
      ),
    },
  ]

  return (
    <Page title={t('audit.title')}>
      <Filters
        filters={[
          { name: 'from', label: t('inspections.from'), type: 'day' },
          { name: 'to', label: t('inspections.to'), type: 'day' },
          {
            name: 'who', label: t('audit.who'), type: 'select',
            options: [...personOptions, ...machines.map((value) => ({ value, label: t(`audit.actor.${value}`) }))],
          },
          { name: 'action', label: t('audit.what'), type: 'select', options: actions },
          { name: 'record', label: t('audit.record'), type: 'select', options: recordOptions },
        ]}
        values={filters} onChange={setFilters}
      />
      <p className="hint table-hint">{t('audit.text')}</p>
      <Table
        caption={t('audit.title')} list={list} columns={columns}
        empty={!names.some((name) => filters[name]) && <EmptyState title={t('audit.empty')}>{t('audit.empty_text')}</EmptyState>}
      />
    </Page>
  )
}

function actorName({ actor_kind: kind, actor_id: id }: AuditEntry, { people }: Lookups): string {
  if (kind !== 'user') return t(`audit.actor.${kind}`)
  return people.find((person) => person.id === id)?.name ?? t('audit.unknown_name')
}

/** The start of a day in this browser's time zone, some days later. The server refuses what is no day. */
function startOf(day: string, daysLater = 0): string | undefined {
  if (!day) return undefined
  const start = new Date(`${day}T00:00`)
  if (Number.isNaN(start.getTime())) return day
  start.setDate(start.getDate() + daysLater) // not always 24 hours
  return start.toISOString()
}

/** The server refuses a value that it does not know, such as one from a mistyped address. */
function toParams(filters: Record<(typeof names)[number], string>, cursor?: string): ListAuditEntriesParams {
  const machine = machines.find((kind) => kind === filters.who)
  return {
    cursor,
    from: startOf(filters.from),
    until: startOf(filters.to, 1),
    actor_id: machine ? undefined : filters.who || undefined,
    actor_kind: machine,
    action: (filters.action || undefined) as AuditAction | undefined,
    record_id: filters.record || undefined,
  }
}
