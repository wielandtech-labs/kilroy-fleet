// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { resumeRemoval, type RemovalCounts, type Retention } from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { useSave } from '../../save.ts'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import Counts, { isNone } from './Counts.tsx'
import { retentionKey } from './retention.ts'

/** Says that a restore has paused the removal, and lets an admin end that. */
export default function Paused({ retention, backupAt }: { retention: Retention; backupAt: string }) {
  const [open, setOpen] = useState(false)
  return (
    <section className="note warning">
      <h2>{t('retention.paused')}</h2>
      <p>{t('retention.paused_why', { time: dateTime(backupAt) })}</p>
      <p>{t('retention.paused_todo')}</p>
      <p><button type="button" onClick={() => setOpen(true)}>{t('retention.resume')}</button></p>
      {open && <ConfirmResume retention={retention} onClose={() => setOpen(false)} />}
    </section>
  )
}

function ConfirmResume({ retention: { keep_months: months, next_removal: counts }, onClose }: { retention: Retention; onClose: () => void }) {
  const notify = useNotify()
  const client = useQueryClient()
  const save = useSave({
    save: (confirmed: RemovalCounts) => call(resumeRemoval({ confirmed })),
    refresh: retentionKey,
    onSaved: () => notify({ tone: 'success', text: t('retention.resumed') }),
  })
  return (
    <Dialog title={t('retention.resume_title')} onClose={onClose}>
      <Form
        submit={t('retention.resume_confirm')} busy={save.isPending} error={save.error}
        onSubmit={() => save.mutate(counts, {
          onSuccess: onClose,
          // The dialog then shows the new numbers.
          onError: (error) => { if (hasCode(error, 'removal_not_confirmed')) void client.invalidateQueries({ queryKey: retentionKey }) },
        })}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{months === null ? t('retention.resume_all') : t('retention.resume_some', { count: months })}</p>
        <p>{t('retention.resume_holds')}</p>
        {isNone(counts) ? <p>{t('retention.next_none')}</p> : (
          <>
            <p>{t('retention.resume_counts')}</p>
            <Counts counts={counts} />
            <p>{t('retention.confirm_undo')}</p>
          </>
        )}
      </Form>
    </Dialog>
  )
}
