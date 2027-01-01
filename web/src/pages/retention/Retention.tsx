// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { getRetention } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Pending from '../../components/Pending.tsx'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import Counts, { isNone } from './Counts.tsx'
import LegalHolds from './LegalHolds.tsx'
import Paused from './Paused.tsx'
import Period from './Period.tsx'
import { retentionKey } from './retention.ts'

/** How long records are kept, what the daily job removes next, and what stops it: legal holds, or a restore. */
export default function Retention() {
  const retention = useQuery({ queryKey: [...retentionKey, 'setting'], queryFn: () => call(getRetention()) })
  const backupAt = retention.data?.restored_backup_at
  return (
    <Page title={t('retention.title')}>
      {retention.data ? (
        <>
          {backupAt && <Paused retention={retention.data} backupAt={backupAt} />}
          <Period saved={retention.data.keep_months} />
          <section>
            <h2>{t('retention.next')}</h2>
            {isNone(retention.data.next_removal) ? <p>{t('retention.next_none')}</p> : (
              <>
                <p className="hint table-hint">{backupAt ? t('retention.next_paused') : t('retention.next_text')}</p>
                <div className="card"><Counts counts={retention.data.next_removal} /></div>
              </>
            )}
          </section>
        </>
      ) : <Pending error={retention.error} retry={retention.refetch} />}
      <LegalHolds />
    </Page>
  )
}
