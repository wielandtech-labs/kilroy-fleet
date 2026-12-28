// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useParams } from 'react-router'
import { createPasswordReset, updateUser, type PasswordResetLink, type User } from '../../api/client.gen.ts'
import { call, errorText } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import Dialog from '../../components/Dialog.tsx'
import { TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { usersKey, useUsers } from '../../lists.ts'
import { useSave } from '../../save.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import Devices from './Devices.tsx'
import UserDialog, { roleNames } from './UserDialog.tsx'

/** One person's account: roles, password link, devices and deactivation. */
export default function UserPage() {
  const { userId } = useParams()
  const users = useUsers() // the server has no way to read one
  const user = users.data?.find(({ id }) => id === userId)
  if (user) return <Account key={user.id} user={user} />
  if (users.data) return <NotFound />
  return (
    <Page title={t('users.title')}>
      {users.error ? (
        <>
          <p role="alert">{errorText(users.error)}</p>
          <button type="button" onClick={() => void users.refetch()}>{t('try_again')}</button>
        </>
      ) : <output>{t('loading')}</output>}
    </Page>
  )
}

function Account({ user }: { user: User }) {
  const notify = useNotify()
  const [open, setOpen] = useState<'edit' | 'status' | null>(null)
  const close = () => setOpen(null)
  const link = useMutation({
    mutationFn: () => call(createPasswordReset(user.id)),
    onError: (error) => notify({ tone: 'error', text: errorText(error) }),
    gcTime: 0, // the link is a secret, so do not keep it
  })
  return (
    <Page
      title={user.name}
      actions={
        <div className="buttons">
          <button type="button" onClick={() => setOpen('edit')}>{t('users.edit')}</button>
          {user.active && (
            <button type="button" aria-disabled={link.isPending} onClick={() => { if (!link.isPending) link.mutate() }}>{t('reset_link.make')}</button>
          )}
          <button type="button" onClick={() => setOpen('status')}>{t(user.active ? 'users.deactivate' : 'users.reactivate')}</button>
        </div>
      }
    >
      <div className="card">
        <dl className="details">
          <div><dt>{t('users.email')}</dt><dd>{user.email}</dd></div>
          <div><dt>{t('users.roles')}</dt><dd>{roleNames(user)}</dd></div>
          <div><dt>{t('users.certify')}</dt><dd>{t(user.permissions.includes('certify_repairs') ? 'users.yes' : 'users.no')}</dd></div>
          <div><dt>{t('users.status')}</dt><dd>{t(user.active ? 'users.active' : 'users.deactivated')}</dd></div>
        </dl>
      </div>
      <Devices user={user} />
      {open === 'edit' && (
        <UserDialog user={user} onClose={close} onSaved={({ name }) => notify({ tone: 'success', text: t('users.saved', { name }) })} />
      )}
      {open === 'status' && <StatusDialog user={user} onClose={close} />}
      {link.data && <LinkDialog user={user} link={link.data} onClose={() => link.reset()} />}
    </Page>
  )
}

function StatusDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const notify = useNotify()
  const { name } = user
  const [deactivates] = useState(user.active) // which changes before the dialog closes
  const save = useSave({
    save: () => call(updateUser(user.id, { active: !deactivates })),
    refresh: usersKey,
    onSaved: () => notify({ tone: 'success', text: t(deactivates ? 'users.is_deactivated' : 'users.is_reactivated', { name }) }),
  })
  return (
    <Confirm
      title={t(deactivates ? 'users.deactivate_title' : 'users.reactivate_title', { name })}
      text={t(deactivates ? 'users.deactivate_text' : 'users.reactivate_text', { name })}
      action={t(deactivates ? 'users.deactivate' : 'users.reactivate')}
      save={save} onClose={onClose}
    />
  )
}

function LinkDialog({ user: { name }, link, onClose }: { user: User; link: PasswordResetLink; onClose: () => void }) {
  const notify = useNotify()
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link.url)
      notify({ tone: 'success', text: t('reset_link.copied') })
    } catch {
      notify({ tone: 'error', text: t('reset_link.not_copied') })
    }
  }
  return (
    <Dialog title={t('reset_link.title', { name })} onClose={onClose}>
      <div className="stack">
        <p>{t('reset_link.text', { name, until: dateTime(link.expires_at) })}</p>
        <TextField label={t('reset_link.link')} hint={t('reset_link.once')} readOnly value={link.url} onFocus={(event) => event.target.select()} />
        <div className="buttons"><button type="button" className="primary" onClick={() => void copy()}>{t('reset_link.copy')}</button></div>
      </div>
    </Dialog>
  )
}
