// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import {
  InspectionResult, InspectionType, listInspectionLog, ScanVerdict,
  type InspectionLogEntry, type ListInspectionLogParams, type Person, type Vehicle,
} from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useList, type Column } from '../../components/Table.tsx'
import { usePeople, useSites, useVehicles } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

const names = ['site', 'vehicle', 'driver', 'from', 'to', 'type', 'result', 'timing', 'verification'] as const
const late = 'late' // the only value of the filter for timing

/** Submitted inspections, and those that never came. The server filters, because there can be many. */
export default function Inspections() {
  const [filters, setFilters] = useFilters(names)
  const vehicles = useVehicles()
  const sites = useSites()
  const people = usePeople()
  const log = useList(['inspection-log', filters], (cursor) => call(listInspectionLog(toParams(filters, cursor))))

  const lookups = [vehicles, sites, people] // the rows only have IDs
  const list = {
    ...log,
    rows: lookups.every((query) => query.data) ? log.rows : undefined,
    error: log.error ?? lookups.find((query) => query.error)?.error ?? null,
    retry: () => {
      if (log.error) log.retry()
      for (const query of lookups) if (query.isError) void query.refetch()
    },
  }

  const address = new URLSearchParams(Object.entries(filters).filter(([, value]) => value)).toString()
  const columns: Column<InspectionLogEntry>[] = [
    {
      header: t('inspections.at'),
      cell: ({ id, at, time_zone, result }) => {
        const time = siteTime(at, time_zone)
        if (result === InspectionResult.missed) return t('inspections.due', { time })
        return <Link to={`/inspections/${id}`} state={{ filters: address }}>{time}</Link>
      },
    },
    { header: t('inspections.vehicle'), cell: (entry) => vehicles.data?.find(({ id }) => id === entry.vehicle_id)?.unit_number },
    { header: t('inspections.type'), cell: (entry) => t(`inspection_type.${entry.inspection_type}`) },
    { header: t('inspections.result'), cell: ({ result, late }) => <><StatusBadge kind="result" value={result} />{late && <> <StatusBadge kind="expected" value="late" /></>}</> },
    {
      header: t('inspections.level'),
      cell: ({ result, verification_level: level }) => {
        if (level) return <StatusBadge kind="scan" value={level} />
        return result !== InspectionResult.missed && t('inspections.no_scans_needed')
      },
    },
    { header: t('inspections.driver'), cell: (entry) => people.data?.find(({ id }) => id === entry.driver_id)?.name },
    { header: t('inspections.site'), cell: (entry) => sites.data?.find(({ id }) => id === entry.site_id)?.name },
  ]

  return (
    <Page title={t('inspections.title')}>
      <Filters
        filters={[
          { name: 'site', label: t('inspections.site'), type: 'select', options: (sites.data ?? []).map(({ id, name }) => ({ value: id, label: name })) },
          { name: 'vehicle', label: t('inspections.vehicle'), type: 'select', options: (vehicles.data ?? []).map(vehicleOption) },
          { name: 'driver', label: t('inspections.driver'), type: 'select', options: (people.data ?? []).map(personOption) },
          { name: 'from', label: t('inspections.from'), type: 'day' },
          { name: 'to', label: t('inspections.to'), type: 'day' },
          {
            name: 'type', label: t('inspections.type'), type: 'select',
            options: Object.values(InspectionType).map((value) => ({ value, label: t(`inspection_type.${value}`) })),
          },
          {
            name: 'result', label: t('inspections.result'), type: 'select',
            options: Object.values(InspectionResult).map((value) => ({ value, label: t(`status.result.${value}`) })),
          },
          { name: 'timing', label: t('inspections.timing'), type: 'select', options: [{ value: late, label: t('status.expected.late') }] },
          {
            name: 'verification', label: t('inspections.level'), type: 'select',
            options: Object.values(ScanVerdict).map((value) => ({ value, label: t(`status.scan.${value}`) })),
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <p className="hint table-hint">
        {t('inspections.days_text')}
        {(filters.driver || filters.timing || filters.verification) && ` ${t('inspections.without_missed')}`}
      </p>
      <Table
        caption={t('inspections.title')} list={list} columns={columns}
        empty={!address && <EmptyState title={t('inspections.empty')}>{t('inspections.empty_text')}</EmptyState>}
      />
    </Page>
  )
}

/** The server refuses a value that it does not know, such as one from a mistyped address. */
function toParams(filters: Record<(typeof names)[number], string>, cursor?: string): ListInspectionLogParams {
  return {
    cursor,
    site_id: filters.site || undefined,
    vehicle_id: filters.vehicle || undefined,
    driver_id: filters.driver || undefined,
    from_day: filters.from || undefined,
    to_day: filters.to || undefined,
    inspection_type: (filters.type || undefined) as InspectionType | undefined,
    result: (filters.result || undefined) as InspectionResult | undefined,
    late: filters.timing === late || undefined,
    verification_level: (filters.verification || undefined) as ScanVerdict | undefined,
  }
}

function vehicleOption({ id, unit_number: unit, status }: Vehicle) {
  return { value: id, label: status === 'retired' ? t('inspections.vehicle_retired', { unit }) : unit }
}

/** Everyone, because someone who drove earlier may have another role now. */
function personOption({ id, name, active }: Person) {
  return { value: id, label: active ? name : t('inspections.driver_deactivated', { name }) }
}
