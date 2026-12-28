// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { createUser, Role, updateUser, type User } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { CheckboxField, CheckboxGroup, Form, isFilled, TextField } from '../../components/Form.tsx'
import { usersKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { t } from '../../text/index.ts'

const allRoles = Object.values(Role) // the server returns them in another order

export const roleOptions = allRoles.map((value) => ({ value, label: t(`role.${value}`) }))

export function roleNames(user: User): string {
  return allRoles.filter((role) => user.roles.includes(role)).map((role) => t(`role.${role}`)).join(', ')
}

interface Values {
  name: string
  email: string
  roles: Role[]
  certify: boolean
}

interface Props {
  /** The user to edit. Leave it out to add one. */
  user?: User
  onClose: () => void
  /** Called after every save, even if the dialog was closed in the meantime. */
  onSaved: (user: User) => void
  /** Called after a save that closes the dialog. */
  onDone?: (user: User) => void
}

export default function UserDialog({ user, onClose, onSaved, onDone }: Props) {
  const client = useQueryClient()
  const { register, handleSubmit, formState: { errors } } = useForm<Values>({
    defaultValues: { name: user?.name, email: user?.email, roles: user?.roles ?? [], certify: user?.permissions.includes('certify_repairs') ?? false },
  })
  const save = useSave({
    save: ({ name, email, roles, certify }: Values) => {
      const values = { name, email, roles, permissions: certify ? ['certify_repairs' as const] : [] }
      return user ? call(updateUser(user.id, values)) : call(createUser(values))
    },
    refresh: usersKey,
    onSaved: (saved) => {
      void client.invalidateQueries({ queryKey: ['session'] }) // it may be the admin's own account
      onSaved(saved)
    },
  })
  return (
    <Dialog title={user ? t('users.edit_title') : t('users.add')} onClose={onClose}>
      <Form
        submit={t('form.save')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: (saved) => { onClose(); onDone?.(saved) } }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('users.name')} maxLength={200} autoComplete="off" error={errors.name?.message} {...register('name', { validate: isFilled })} />
        <TextField
          label={t('users.email')} hint={t('users.email_hint')} type="email" maxLength={254} autoComplete="off" error={errors.email?.message}
          {...register('email', { validate: (email) => /^[^\s@]+@[^\s@]+$/.test(email.trim()) || t('form.email') })}
        />
        <CheckboxGroup
          label={t('users.roles')} hint={t('users.roles_hint')} options={roleOptions}
          error={errors.roles?.message} {...register('roles', { required: t('form.choose_some') })}
        />
        <CheckboxField label={t('users.certify')} hint={t('users.certify_hint')} {...register('certify')} />
      </Form>
    </Dialog>
  )
}
