// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import {
  countDefects, DefectOrder, DefectSeverity, listDefects, type Certification, type Defect, type DefectStatus,
} from '../../api/client.gen.ts'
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
import { ages, reportedWithin } from './age.ts'
import AssignForm from './AssignForm.tsx'
import { defectName, isPending, isShop, listKey, statusesIn, useNames, type Tab } from './defects.ts'
import SeverityBadge from './SeverityBadge.tsx'

const me = 'me' // rather than an ID, so that everyone can use the same link
const names = ['tab', 'site', 'vehicle', 'severity', 'status', 'component', 'age', 'assigned'] as const
type Values = Record<(typeof names)[number], string>

/** The defects that still have to be dealt with, in the order in which to do it, and those that are fixed. */
export default function Defects() {
  const { data: user } = useSession()
  const [filters, setFilters] = useFilters(names)
  const vehicles = useVehicles()
  const sites = useSites()
  const people = useNames()
  // A link can name just a status, which only one of the tabs has.
  const tab = tabOf(filters)
  const isFixed = tab === 'fixed'
  const statuses = filters.status ? [filters.status as DefectStatus] : statusesIn[tab]
  const defects = useList([...listKey, filters], (cursor) => call(listDefects({
    ...toParams(filters, user?.id), cursor, status: statuses, order: isFixed ? DefectOrder.newest : undefined,
  })))
  // The number on a tab is what it holds once it is opened, which clears the status.
  const counted = { ...filters, tab: '', status: '' }
  const counts = useQuery({ queryKey: [...listKey, 'counts', counted], queryFn: () => call(countDefects(toParams(counted, user?.id))) })

  const lookups = [vehicles, sites, people.query] // the defects only have IDs
  const list = {
    ...defects,
    rows: vehicles.data && sites.data && people.isReady ? defects.rows : undefined,
    error: defects.error ?? lookups.find((query) => query.error)?.error ?? null,
    retry: () => {
      if (defects.error) defects.retry()
      for (const query of lookups) if (query.isError) void query.refetch()
    },
  }

  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set())
  const pick = (ids: string[], on: boolean) => setPicked((before) => {
    const after = new Set(before)
    for (const id of ids) {
      if (on) after.add(id)
      else after.delete(id)
    }
    return after
  })
  const canAssign = !isFixed && !!user && isShop(user)
  const shown = list.rows ?? []

  const address = toAddress(filters)
  const card = (defect: Defect) => {
    const vehicle = vehicles.data?.find(({ id }) => id === defect.vehicle_id)
    const site = sites.data?.find(({ id }) => id === vehicle?.site_id)
    const timeZone = site?.time_zone ?? 'UTC'
    const name = defectName(defect, vehicle?.unit_number)
    const { assignee_id: assignee, last_certification: certification } = defect
    return (
      <li key={defect.id}>
        <div className="queue-head">
          <h2><Link to={`/defects/${defect.id}`} state={{ filters: address }}>{name}</Link></h2>
          {canAssign && (
            <label className="pick">
              <input type="checkbox" checked={picked.has(defect.id)} onChange={(event) => pick([defect.id], event.target.checked)} />
              <span className="hidden">{t('defects.pick', { name, note: defect.note })}</span>
            </label>
          )}
        </div>
        <p className="badges"><SeverityBadge value={defect.severity} /><StatusBadge kind="defect" value={defect.status} /></p>
        {vehicle && <p className="badges">{t('defects.vehicle_status')} <StatusBadge kind="vehicle" value={vehicle.vehicle_status} /></p>}
        <p className="as-written shortened">{defect.note}</p>
        {certification && (
          <Certified certification={certification} counts={!isPending(defect)} signer={people.nameOf(certification.signer_id)} timeZone={timeZone} />
        )}
        <p className="hint">
          {t('defects.reported', { time: siteTime(defect.reported_at, timeZone) })}
          {site && ` · ${t('defects.at_site', { site: site.name })}`}
          {assignee && ` · ${assignee === user?.id ? t('defects.assigned_to_me') : t('defects.assigned_to', { name: people.nameOf(assignee) })}`}
        </p>
      </li>
    )
  }

  const isFiltered = Object.values(counted).some(Boolean) || !!filters.status
  return (
    <Page title={t('defects.title')}>
      <nav className="tabs" aria-label={t('defects.tabs')}>
        {(['pending', 'fixed'] as const).map((one) => (
          <Link
            key={one} to={{ search: toAddress({ ...counted, tab: one === 'fixed' ? one : '' }) }}
            aria-current={one === tab ? 'page' : undefined}
          >
            {counts.data ? t(`defects.${one}_count`, { number: counts.data[one] }) : t(`defects.${one}`)}
          </Link>
        ))}
      </nav>
      <Filters
        filters={[
          { name: 'site', label: t('defects.site'), type: 'select', options: (sites.data ?? []).map(({ id, name }) => ({ value: id, label: name })) },
          {
            name: 'status', label: t('defects.status'), type: 'select',
            options: statusesIn[tab].map((value) => ({ value, label: t(`status.defect.${value}`) })),
          },
          {
            name: 'vehicle', label: t('defects.vehicle'), type: 'select',
            options: (vehicles.data ?? []).map(({ id, unit_number: unit, status }) => (
              { value: id, label: status === 'retired' ? t('defects.vehicle_retired', { unit }) : unit }
            )),
          },
          {
            name: 'severity', label: t('defects.severity'), type: 'select',
            options: Object.values(DefectSeverity).map((value) => ({ value, label: t(`severity.${value}`) })),
          },
          { name: 'component', label: t('defects.component'), type: 'search' },
          { name: 'age', label: t('defects.age'), type: 'select', options: ages.map((value) => ({ value, label: t(`defects.ages.${value}`) })) },
          { name: 'assigned', label: t('defects.assigned'), type: 'select', unset: t('defects.anyone'), options: [{ value: me, label: t('defects.me') }] },
        ]}
        // The tab stays, even if only the status that was just cleared told which one it is.
        values={filters} onChange={(changes) => setFilters({ ...changes, tab: isFixed ? tab : '' })}
      />
      {canAssign && (
        <AssignForm
          defects={shown.filter(({ id }) => picked.has(id))} people={people.query.data ?? []}
          all={shown.length > 0 && shown.every(({ id }) => picked.has(id))}
          onAll={(on) => pick(shown.map(({ id }) => id), on)} onAssigned={(ids) => pick(ids, false)}
        />
      )}
      <p className="hint table-hint">{t(isFixed ? 'defects.order_fixed' : 'defects.order')}</p>
      <Pages
        list={list}
        empty={!isFiltered && (
          <EmptyState title={t(isFixed ? 'defects.empty_fixed' : 'defects.empty')}>{t(isFixed ? 'defects.empty_fixed_text' : 'defects.empty_text')}</EmptyState>
        )}
      >
        {(rows) => <ol className="queue" aria-busy={list.busy}>{rows.map(card)}</ol>}
      </Pages>
    </Page>
  )
}

/** Who signed that a defect is dealt with, when, and the exact words. */
function Certified({ certification, counts, signer, timeZone }: { certification: Certification; counts: boolean; signer: string; timeZone: string }) {
  const { statement, reason, signed_at: signedAt } = certification
  return (
    <div className="certified">
      <p><strong>{t('defects.certified', { name: signer, time: siteTime(signedAt, timeZone) })}</strong></p>
      <p className="as-written">{statement}</p>
      {reason && <p className="as-written">{t('defects.certified_reason', { reason })}</p>}
      {!counts && <p>{t('defect.no_longer')}</p>}
    </div>
  )
}

function tabOf({ tab, status }: Values): Tab {
  if (status) return statusesIn.fixed.includes(status as DefectStatus) ? 'fixed' : 'pending'
  return tab === 'fixed' ? 'fixed' : 'pending'
}

function toAddress(filters: Values): string {
  return new URLSearchParams(Object.entries(filters).filter(([, value]) => value)).toString()
}

/** What the list and the counts have in common. The server refuses a value that it does not know. */
function toParams(filters: Values, userId?: string) {
  return {
    site_id: filters.site || undefined,
    vehicle_id: filters.vehicle || undefined,
    severity: (filters.severity || undefined) as DefectSeverity | undefined,
    component_name: filters.component || undefined,
    assignee_id: filters.assigned === me ? userId : undefined,
    ...reportedWithin(filters.age),
  }
}
