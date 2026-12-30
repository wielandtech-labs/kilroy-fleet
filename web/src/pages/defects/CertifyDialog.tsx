// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { CertificationKind, certifyDefect, confirmPassword, listCertificationStatements, type Defect, type User } from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, isFilled, RadioGroup, TextAreaField, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { deleteDraft, draftKey, readDraft, useDraft } from '../../drafts.ts'
import { t } from '../../text/index.ts'
import { workAccountUrl } from '../../workAccount.ts'
import { defectKey, isOutdated, showDefect } from './defects.ts'
import { hasUnrecordedWork } from './WorkForm.tsx'

interface Values {
  kind: CertificationKind | null
  reason: string
  password: string
}

// Never the password. The kind is left out too, so that each signature starts with that choice.
const keepReason = ({ reason }: Values) => (reason ? { reason } : null)

interface Props {
  defect: Defect
  name: string
  user: User
  onClose: () => void
  onSigned: () => void
}

/** Shows the statement in full and signs it, which is the only way to resolve a defect. */
export default function CertifyDialog({ defect, name, user, onClose, onSigned }: Props) {
  const client = useQueryClient()
  const notify = useNotify()
  // The signature covers the history that was on the screen before this opened, not what came since.
  const [revision] = useState(defect.revision)
  const [needsPassword, setNeedsPassword] = useState(false)
  const statements = useQuery({
    queryKey: ['certification-statements'], queryFn: async () => (await call(listCertificationStatements())).statements,
    staleTime: Infinity, // the wording must not change while someone reads it
  })
  const reasonKey = draftKey('certify', user.id, defect.id)
  const [saved] = useState(() => readDraft<Values>(reasonKey))
  const form = useForm<Values>({ defaultValues: { kind: null, reason: saved.reason ?? '', password: '' } })
  const { register, handleSubmit, control, setFocus, formState: { errors } } = form
  useDraft(form, reasonKey, keepReason)
  const kind = useWatch({ control, name: 'kind' })
  const statement = statements.data?.find((one) => one.kind === kind)

  const sign = useMutation({
    mutationFn: async ({ reason, password }: Values) => {
      if (needsPassword) await call(confirmPassword({ password }))
      return call(certifyDefect(defect.id, {
        revision, kind: statement!.kind, statement_version: statement!.version,
        reason: kind === CertificationKind.repair_unnecessary ? reason : undefined,
      }))
    },
    onSuccess: (detail) => {
      deleteDraft(reasonKey)
      showDefect(client, detail)
      notify({ tone: 'success', text: t('defect.signed') })
      onSigned()
    },
    onError: async (error) => {
      if (hasCode(error, 'confirmation_needed')) setNeedsPassword(true)
      if (hasCode(error, 'statement_changed')) await statements.refetch()
      if (isOutdated(error)) {
        await client.invalidateQueries({ queryKey: defectKey(defect.id) })
        notify({ tone: 'error', text: t('defect.changed_while_signing') })
        onClose()
      }
    },
  })
  useEffect(() => { if (needsPassword) setFocus('password') }, [needsPassword, setFocus])

  const isWrong = hasCode(sign.error, 'invalid_credentials')
  const needsWorkAccount = hasCode(sign.error, 'work_account_confirmation_needed')
  const isExplained = isWrong || needsWorkAccount || hasCode(sign.error, 'confirmation_needed') || isOutdated(sign.error)
  return (
    <Dialog title={t('defect.certify_title', { name })} onClose={onClose}>
      {!statements.data ? <Pending error={statements.error} retry={statements.refetch} /> : (
        <Form
          submit={t('defect.sign')} busy={sign.isPending} error={isExplained ? undefined : sign.error}
          onSubmit={handleSubmit((values) => sign.mutate(values))}
          actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
        >
          {hasUnrecordedWork(user, defect) && <p className="note warning">{t('defect.unrecorded')}</p>}
          <RadioGroup
            label={t('defect.kind')} error={errors.kind?.message}
            options={Object.values(CertificationKind).map((value) => ({ value, label: t(`defect.kinds.${value}`) }))}
            {...register('kind', { required: t('form.choose') })}
          />
          <div aria-live="polite">
            {statement && (
              <div className="statement">
                <p className="hint">{t('defect.statement')}</p>
                <p className="as-written">{statement.text}</p>
              </div>
            )}
          </div>
          {kind === CertificationKind.repair_unnecessary && (
            <TextAreaField
              label={t('defect.reason')} hint={t('defect.reason_hint')} maxLength={2000} error={errors.reason?.message}
              {...register('reason', { validate: isFilled })}
            />
          )}
          {needsPassword && (
            <TextField
              label={t('defect.password')} hint={t('defect.password_hint')} type="password" autoComplete="current-password"
              error={errors.password?.message ?? (isWrong ? t('defect.password_wrong') : undefined)}
              {...register('password', { required: t('form.required') })}
            />
          )}
          {needsWorkAccount && (
            <div className="note" role="alert">
              <p>{t('defect.work_account')}</p>
              <p><a className="button" href={workAccountUrl(`/defects/${defect.id}`, true)}>{t('defect.work_account_confirm')}</a></p>
            </div>
          )}
          <p className="hint">{t('defect.sign_as', { name: user.name })}</p>
        </Form>
      )}
    </Dialog>
  )
}
