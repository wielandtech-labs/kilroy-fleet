// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import { DefectSeverity, DefectStatus, listDefects, type Defect } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Pages, useList } from '../../components/Table.tsx'
import { useSites, useVehicles } from '../../lists.ts'
import { useSession } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { defectName, listKey, statusesOf, useNames } from './defects.ts'
import SeverityBadge from './SeverityBadge.tsx'

const me = 'me' // rather than an ID, so that everyone can use the same link

/** What there is to repair, in the order in which to do it. */
export default function Defects() {
  const { data: user } = useSession()
  const [filters, setFilters] = useFilters(['site', 'severity', 'status', 'assigned'])
  const vehicles = useVehicles()
  const sites = useSites()
  const names = useNames()
  const queue = useList([...listKey, filters], (cursor) => call(listDefects({
    cursor,
    site_id: filters.site || undefined,
    severity: (filters.severity || undefined) as DefectSeverity | undefined,
    status: statusesOf(filters.status),
    assignee_id: filters.assigned === me ? user?.id : undefined,
  })))

  const lookups = [vehicles, sites, names.query] // the defects only have IDs
  const list = {
    ...queue,
    rows: vehicles.data && sites.data && names.isReady ? queue.rows : undefined,
    error: queue.error ?? lookups.find((query) => query.error)?.error ?? null,
    retry: () => {
      if (queue.error) queue.retry()
      for (const query of lookups) if (query.isError) void query.refetch()
    },
  }

  const address = new URLSearchParams(Object.entries(filters).filter(([, value]) => value)).toString()
  const card = (defect: Defect) => {
    const vehicle = vehicles.data?.find(({ id }) => id === defect.vehicle_id)
    const site = sites.data?.find(({ id }) => id === vehicle?.site_id)
    const { assignee_id: assignee } = defect
    return (
      <li key={defect.id}>
        <h2><Link to={`/defects/${defect.id}`} state={{ filters: address }}>{defectName(defect, vehicle?.unit_number)}</Link></h2>
        <p className="badges"><SeverityBadge value={defect.severity} /><StatusBadge kind="defect" value={defect.status} /></p>
        {vehicle && <p className="badges">{t('defects.vehicle')} <StatusBadge kind="vehicle" value={vehicle.vehicle_status} /></p>}
        <p className="as-written shortened">{defect.note}</p>
        <p className="hint">
          {t('defects.reported', { time: siteTime(defect.reported_at, site?.time_zone ?? 'UTC') })}
          {site && ` · ${t('defects.at_site', { site: site.name })}`}
          {assignee && ` · ${assignee === user?.id ? t('defects.assigned_to_me') : t('defects.assigned_to', { name: names.nameOf(assignee) })}`}
        </p>
      </li>
    )
  }

  return (
    <Page title={t('defects.title')}>
      <Filters
        filters={[
          { name: 'site', label: t('defects.site'), type: 'select', options: (sites.data ?? []).map(({ id, name }) => ({ value: id, label: name })) },
          {
            name: 'severity', label: t('defects.severity'), type: 'select',
            options: Object.values(DefectSeverity).map((value) => ({ value, label: t(`severity.${value}`) })),
          },
          {
            name: 'status', label: t('defects.status'), type: 'select', unset: t('defects.pending'),
            options: Object.values(DefectStatus).map((value) => ({ value, label: t(`status.defect.${value}`) })),
          },
          { name: 'assigned', label: t('defects.assigned'), type: 'select', unset: t('defects.anyone'), options: [{ value: me, label: t('defects.me') }] },
        ]}
        values={filters} onChange={setFilters}
      />
      <p className="hint table-hint">{t('defects.order')}</p>
      <Pages list={list} empty={!address && <EmptyState title={t('defects.empty')}>{t('defects.empty_text')}</EmptyState>}>
        {(rows) => <ol className="queue" aria-busy={list.busy}>{rows.map(card)}</ol>}
      </Pages>
    </Page>
  )
}
