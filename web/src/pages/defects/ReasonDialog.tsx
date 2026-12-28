// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { changeDefectSeverity, changeDefectStatus, DefectSeverity, DefectStatus, type Defect, type User } from '../../api/client.gen.ts'
import { errorText, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, isFilled, TextAreaField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { deleteDraft, draftKey, readDraft, useDraft } from '../../drafts.ts'
import { t } from '../../text/index.ts'
import { isOutdated, useChange } from './defects.ts'

/** The changes that ask why, and what to call them in the texts. */
export type ReasonedChange = 'reopen' | 'lower' | 'raise'

interface Values { reason: string }

const keepReason = ({ reason }: Values) => (reason ? { reason } : null)

interface Props {
  change: ReasonedChange
  defect: Defect
  user: User
  onClose: () => void
  onDone: () => void
}

/** Reopens a defect or changes its severity, and asks why. A typed reason survives closing the page. */
export default function ReasonDialog({ change, defect, user, onClose, onDone }: Props) {
  const notify = useNotify()
  // The user decided on what was on the screen before this opened, not on what came since.
  const [{ id, revision }] = useState(defect)
  const key = draftKey(change, user.id, id)
  const [saved] = useState(() => readDraft<Values>(key))
  const form = useForm<Values>({ defaultValues: { reason: saved.reason ?? '' } })
  const { register, handleSubmit, formState: { errors } } = form
  useDraft(form, key, keepReason)

  const save = useChange(
    id,
    ({ reason: typed }: Values) => {
      const reason = typed.trim() || undefined
      if (change === 'reopen') return changeDefectStatus(id, { revision, status: DefectStatus.open, reason })
      return changeDefectSeverity(id, { revision, severity: change === 'raise' ? DefectSeverity.safety : DefectSeverity.minor, reason })
    },
    () => {
      deleteDraft(key)
      notify({ tone: 'success', text: t(`defect.${change}.done`) })
    },
  )
  const send = (values: Values) => save.mutate(values, {
    onSuccess: onDone,
    onError: (error) => {
      if (!isOutdated(error)) return
      // The page behind this shows the latest now, so the user can decide again. useChange has reported the other code.
      if (!hasCode(error, 'defect_not_pending')) notify({ tone: 'error', text: errorText(error) })
      onClose()
    },
  })

  return (
    <Dialog title={t(`defect.${change}.title`)} onClose={onClose}>
      <Form
        submit={t(`defect.${change}.submit`)} busy={save.isPending} error={isOutdated(save.error) ? undefined : save.error}
        onSubmit={handleSubmit(send)}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t(`defect.${change}.text`)}</p>
        <TextAreaField
          label={t(`defect.${change}.reason`)} hint={t(`defect.${change}.hint`)} maxLength={2000} readOnly={save.isPending} error={errors.reason?.message}
          {...register('reason', { validate: change === 'raise' ? undefined : isFilled })}
        />
      </Form>
    </Dialog>
  )
}
