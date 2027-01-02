// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { forgetPhone, listPhones, type HeldReport, type Phone } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList, type Column } from '../../components/Table.tsx'
import { contains, limit, readAll, usePeople } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

const phonesKey = ['phones']
const shownAtOnce = 3

const isStuck = (phone: Phone) => phone.held.some((report) => report.needs_attention)

/** What each phone said it holds: those with stuck work first, then the last to report. */
export default function Phones() {
  const isAdmin = useIsAdmin()
  const [forgetting, setForgetting] = useState<Phone | null>(null)
  const [filters, setFilters] = useFilters(['q', 'show'])
  const people = usePeople()
  const phones = useQuery({
    queryKey: phonesKey,
    queryFn: async () => (await readAll((cursor) => call(listPhones({ limit, cursor }))))
      .sort((a, b) => Number(isStuck(b)) - Number(isStuck(a)) || Date.parse(b.reported_at) - Date.parse(a.reported_at)),
  })
  const person = (id: string) => people.data?.find((one) => one.id === id)?.name ?? t('phones.unknown_person')
  const both = {
    data: people.data && phones.data,
    error: phones.error ?? people.error,
    refetch: () => Promise.all([phones, people].filter((query) => query.isError).map((query) => query.refetch())),
  }
  const list = useLocalList(both, filters, (phone) =>
    (filters.show !== 'attention' || isStuck(phone)) && (filters.show !== 'holding' || phone.held.length > 0)
    && contains(filters.q, phone.name, ...phone.held.flatMap((report) => [report.unit_number, person(report.driver_id)])))

  const columns: Column<Phone>[] = [
    { header: t('phones.name'), cell: (phone) => phone.name },
    { header: t('phones.held'), cell: (phone) => <Held reports={phone.held} person={person} /> },
    {
      header: t('phones.reported'),
      cell: (phone) => <>{dateTime(phone.reported_at)}<p className="hint">{t('phones.reported_by', { name: person(phone.reported_by) })}</p></>,
    },
    { header: t('phones.app'), cell: (phone) => <>{t('phones.version', { version: phone.app_version })}<p className="hint">{phone.platform}</p></> },
  ]
  if (isAdmin) {
    columns.push({
      header: t('table.actions'),
      cell: (phone) => (
        <button type="button" aria-label={t('phones.forget_named', { name: phone.name })} onClick={() => setForgetting(phone)}>
          {t('phones.forget')}
        </button>
      ),
    })
  }
  return (
    <Page title={t('phones.title')}>
      <div className="note">
        <p>{t('phones.text')}</p>
        <p>{t('phones.todo')}</p>
      </div>
      <Filters
        filters={[
          { name: 'q', label: t('phones.search'), type: 'search' },
          {
            name: 'show', label: t('phones.show'), type: 'select',
            options: [{ value: 'attention', label: t('phones.show_attention') }, { value: 'holding', label: t('phones.show_holding') }],
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('phones.title')} list={list} columns={columns}
        empty={phones.data?.length === 0 && <EmptyState title={t('phones.empty')}>{t('phones.empty_text')}</EmptyState>}
      />
      {forgetting && <ForgetDialog phone={forgetting} onClose={() => setForgetting(null)} />}
    </Page>
  )
}

function Held({ reports, person }: { reports: HeldReport[]; person: (id: string) => string }) {
  if (reports.length === 0) return t('phones.nothing')
  const items = (
    <ul className="held">
      {reports.map((report) => (
        <li key={report.id}>
          <p>{t(`phones.${report.kind}`, { unit: report.unit_number })} <State report={report} /></p>
          <p className="hint">{t('phones.signed', { driver: person(report.driver_id), time: dateTime(report.signed_at) })}</p>
          {report.refusal && <p>{refusalText(report.refusal)}</p>}
        </li>
      ))}
    </ul>
  )
  if (reports.length <= shownAtOnce) return items
  return <details><summary>{t('phones.count', { count: reports.length })}</summary>{items}</details>
}

function State({ report }: { report: HeldReport }) {
  if (report.refusal) return <span className="badge danger">{t('phones.refused')}</span>
  return <span className={`badge ${report.needs_attention ? 'warning' : 'neutral'}`}>{t(report.needs_attention ? 'phones.stuck' : 'phones.waiting')}</span>
}

function refusalText(code: string): string {
  switch (code) {
    case 'inspection_unfinished':
    case 'inspection_differs':
    case 'vehicle_already_inspected':
    case 'walkaround_taken':
    case 'review_differs':
    case 'not_found':
    case 'forbidden':
    case 'photo_damaged':
      return t(`phones.refusal.${code}`)
    default:
      return t('phones.refusal.other', { code })
  }
}

function ForgetDialog({ phone, onClose }: { phone: Phone; onClose: () => void }) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(forgetPhone(phone.id)),
    refresh: phonesKey,
    onSaved: () => notify({ tone: 'success', text: t('phones.forgotten') }),
  })
  const count = phone.held.length
  return (
    <Confirm
      title={t('phones.forget_named', { name: phone.name })} action={t('phones.forget')} save={save} onClose={onClose}
      text={count > 0 ? `${t('phones.forget_held', { count })} ${t('phones.forget_text')}` : t('phones.forget_text')}
    />
  )
}
