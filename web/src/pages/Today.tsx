// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { getToday, type Today as Numbers } from '../api/client.gen.ts'
import { call, errorText } from '../api/errors.ts'
import EmptyState from '../components/EmptyState.tsx'
import { Filters, useFilters } from '../components/Filters.tsx'
import Pending from '../components/Pending.tsx'
import { siteOptions, useSites } from '../lists.ts'
import Page from '../shell/Page.tsx'
import { calendarDay, dateTime } from '../text/dates.ts'
import { t } from '../text/index.ts'

const refreshEvery = 60_000 // milliseconds

/** What a manager should look at now. */
export default function Today() {
  const [filters, setFilters] = useFilters(['site'])
  const sites = useSites()
  const today = useQuery({
    queryKey: ['today', filters.site],
    queryFn: () => call(getToday({ site_id: filters.site || undefined })),
    refetchInterval: refreshEvery, // stops while the browser tab is hidden, and it refreshes when shown again
  })
  return (
    <Page title={t('today.title')}>
      <Filters
        filters={[{ name: 'site', label: t('today.site'), type: 'select', options: siteOptions(sites.data) }]}
        values={filters} onChange={setFilters}
      />
      {today.data ? (
        <>
          {today.error && <p role="alert" className="note danger">{t('today.outdated', { problem: errorText(today.error) })}</p>}
          <Attention numbers={today.data} site={filters.site} />
        </>
      ) : <Pending error={today.error} retry={today.refetch} />}
    </Page>
  )
}

function Attention({ numbers, site }: { numbers: Numbers; site: string }) {
  const { from_day: from, to_day: to } = numbers
  const address = (path: string, filters: Record<string, string>) => `${path}?${new URLSearchParams(site ? { site, ...filters } : filters)}`
  const inspections = (filters: Record<string, string>) => address('/inspections', { from, to, ...filters })
  const rows = [
    { label: t('today.missed'), count: numbers.missed_inspections, to: inspections({ result: 'missed' }) },
    { label: t('today.late'), count: numbers.late_inspections, to: inspections({ timing: 'late' }) },
    { label: t('today.do_not_operate'), count: numbers.do_not_operate_vehicles, to: address('/vehicles', { condition: 'do_not_operate' }) },
    { label: t('today.safety_defects'), count: numbers.safety_defects, to: address('/defects', { severity: 'safety' }) },
    { label: t('today.unverified'), count: numbers.unverified_inspections, to: inspections({ verification: 'unverified' }) },
    { label: t('today.rejected'), count: numbers.rejected_inspections, to: inspections({ verification: 'rejected' }) },
    { label: t('today.phones'), count: numbers.phones_needing_attention, to: '/phones?show=attention' }, // a phone has no site
  ]
  return (
    <>
      <p className="hint table-hint">
        {from === to ? calendarDay(from) : t('today.two_days', { from: calendarDay(from), to: calendarDay(to) })}
        {' · '}
        {t('today.updated', { time: dateTime(numbers.as_of) })}
      </p>
      {rows.every(({ count }) => count === 0) ? <EmptyState title={t('today.empty')}>{t('today.empty_text')}</EmptyState> : (
        <>
          <ul className="numbers">
            {rows.map((row) => (
              <li key={row.label} className={row.count > 0 ? 'some' : undefined}>
                <Link to={row.to}><strong>{row.count}</strong> {row.label}</Link>
              </li>
            ))}
          </ul>
          <p className="hint">{t('today.explained')}</p>
        </>
      )}
    </>
  )
}
