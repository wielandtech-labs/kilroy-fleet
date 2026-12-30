// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { getUserSignIn, issuePin, removePin, unlinkWorkAccount, type TemporaryPin, type User, type UserSignIn as SignIn } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import CopyField from '../../components/CopyField.tsx'
import Dialog from '../../components/Dialog.tsx'
import { Form, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { usersKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

// Below the users, because a change to one can take their PIN away.
const signInKey = (user: User) => [...usersKey, user.id, 'sign-in']

/** The driver code, PIN and work account of an active user. */
export default function UserSignIn({ user }: { user: User }) {
  const [open, setOpen] = useState<'issue' | 'remove' | 'unlink' | null>(null)
  const [issued, setIssued] = useState<TemporaryPin | null>(null)
  const { data, error, refetch } = useQuery({ queryKey: signInKey(user), queryFn: () => call(getUserSignIn(user.id)) })
  const close = () => setOpen(null)
  return (
    <section>
      <h2>{t('user_sign_in.title')}</h2>
      {!data ? <Pending error={error} retry={refetch} /> : (
        <div className="card">
          <dl className="details">
            <div><dt>{t('user_sign_in.code')}</dt><dd>{data.driver_code ?? t('user_sign_in.no_code')}</dd></div>
            <div><dt>{t('user_sign_in.pin')}</dt><dd>{t(`pin_status.${data.pin_status}`)}</dd></div>
            <div><dt>{t('user_sign_in.work_account')}</dt><dd>{t(data.work_account ? 'user_sign_in.linked' : 'user_sign_in.not_linked')}</dd></div>
          </dl>
          <div className="buttons">
            {user.roles.includes('driver') && (
              <button type="button" onClick={() => setOpen('issue')}>{t(data.driver_code ? 'user_sign_in.issue_again' : 'user_sign_in.issue')}</button>
            )}
            {data.driver_code && <button type="button" onClick={() => setOpen('remove')}>{t('user_sign_in.remove')}</button>}
            {data.work_account && <button type="button" onClick={() => setOpen('unlink')}>{t('user_sign_in.unlink')}</button>}
          </div>
        </div>
      )}
      {open === 'issue' && data && <IssueDialog user={user} current={data} onIssued={setIssued} onClose={close} />}
      {open === 'remove' && <RemoveDialog user={user} onClose={close} />}
      {open === 'unlink' && <UnlinkDialog user={user} onClose={close} />}
      {issued && !open && (
        <Dialog title={t('user_sign_in.issued_title', { name: user.name })} onClose={() => setIssued(null)}>
          <div className="stack">
            <p>{t('user_sign_in.issued_text', { name: user.name, code: issued.driver_code, until: dateTime(issued.expires_at) })}</p>
            <CopyField label={t('user_sign_in.temporary_pin')} value={issued.pin} action={t('user_sign_in.copy')} copied={t('user_sign_in.copied')} />
          </div>
        </Dialog>
      )}
    </section>
  )
}

interface Props {
  user: User
  onClose: () => void
}

function IssueDialog({ user, current, onIssued, onClose }: Props & { current: SignIn; onIssued: (pin: TemporaryPin) => void }) {
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { code: current.driver_code ?? '' } })
  const save = useSave({
    save: (code: string) => call(issuePin(user.id, { driver_code: code })),
    refresh: signInKey(user),
    onSaved: onIssued,
    isSecret: true,
  })
  return (
    <Dialog title={t('user_sign_in.issue_title', { name: user.name })} onClose={onClose}>
      <Form
        submit={t('user_sign_in.issue_submit')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit(({ code }) => save.mutate(code.trim(), { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        {current.driver_code && <p>{t('user_sign_in.issue_again_text', { name: user.name })}</p>}
        <TextField
          label={t('user_sign_in.code')} hint={t('user_sign_in.code_hint')} maxLength={20} autoComplete="off" error={errors.code?.message}
          {...register('code', { validate: (code) => /^[a-z0-9-]+$/i.test(code.trim()) || t('user_sign_in.code_invalid') })}
        />
      </Form>
    </Dialog>
  )
}

function RemoveDialog({ user, onClose }: Props) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(removePin(user.id)),
    refresh: signInKey(user),
    onSaved: () => notify({ tone: 'success', text: t('user_sign_in.removed') }),
  })
  return (
    <Confirm
      title={t('user_sign_in.remove_title', { name: user.name })} text={t('user_sign_in.remove_text', { name: user.name })}
      action={t('user_sign_in.remove')} save={save} onClose={onClose}
    />
  )
}

function UnlinkDialog({ user, onClose }: Props) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(unlinkWorkAccount(user.id)),
    refresh: signInKey(user),
    onSaved: () => notify({ tone: 'success', text: t('user_sign_in.unlinked') }),
  })
  return (
    <Confirm
      title={t('user_sign_in.unlink_title', { name: user.name })} text={t('user_sign_in.unlink_text', { name: user.name })}
      action={t('user_sign_in.unlink')} save={save} onClose={onClose}
    />
  )
}
