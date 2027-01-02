// SPDX-License-Identifier: AGPL-3.0-or-later
import { listCrashReports, type CrashReport } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Table, useList } from '../../components/Table.tsx'
import { usePeople } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { deviceName } from '../users/Devices.tsx'

/** The bugs that broke the app or the dashboard. */
export default function CrashReports() {
  const list = useList(['crash-reports'], (cursor) => call(listCrashReports({ cursor })))
  const people = usePeople()
  return (
    <Page title={t('crash_reports.title')}>
      <p className="note">{t('crash_reports.text')}</p>
      <Table
        caption={t('crash_reports.title')} list={list}
        empty={<EmptyState title={t('crash_reports.empty')}>{t('crash_reports.empty_text')}</EmptyState>}
        columns={[
          {
            header: t('crash_reports.message'),
            cell: (report) => (
              <>
                <span className="long">{report.message}</span>
                {report.stack && <details><summary>{t('crash_reports.stack')}</summary><pre className="trace">{report.stack}</pre></details>}
              </>
            ),
          },
          { header: t('crash_reports.at'), cell: (report) => dateTime(report.happened_at) },
          {
            header: t('crash_reports.where'),
            cell: (report) => <>{t(`crash_reports.${report.source}`, { version: report.version })}<p className="hint long">{report.screen}</p></>,
          },
          { header: t('crash_reports.device'), cell: (report) => <Device report={report} /> },
          { header: t('crash_reports.user'), cell: (report) => people.data?.find(({ id }) => id === report.user_id)?.name },
        ]}
      />
    </Page>
  )
}

function Device({ report: { source, platform, phone_name: phone } }: { report: CrashReport }) {
  if (source === 'dashboard') return deviceName({ kind: 'browser', name: platform })
  return <>{phone ?? t('devices.unknown')}<p className="hint">{platform}</p></>
}
