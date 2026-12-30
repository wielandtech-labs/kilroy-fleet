// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { getSignInSettings, Role, saveSignInSettings, type SignInSettings as Settings, type SignInSettingsChange, type User } from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import { CheckboxField, CheckboxGroup, Form, isFilled, SelectField, TextField } from '../../components/Form.tsx'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { useUsers } from '../../lists.ts'
import { useSave } from '../../save.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'

const settingsKey = ['sign-in-settings']
const maxDays = 30

/** How people sign in: the provider of the work accounts, who needs one, and PINs without a connection. */
export default function SignInSettings() {
  // Read only when the page opens, because the form holds unsaved changes.
  const saved = useQuery({ queryKey: settingsKey, queryFn: () => call(getSignInSettings()), staleTime: Infinity, gcTime: 0 })
  const users = useUsers()
  return (
    <Page title={t('sign_in_settings.title')}>
      {saved.data && users.data ? <SettingsForm saved={saved.data} users={users.data} /> : (
        <Pending error={saved.error ?? users.error} retry={() => (saved.error ? saved : users).refetch()} />
      )}
    </Page>
  )
}

interface Values {
  hasProvider: boolean
  issuer: string
  clientId: string
  clientSecret: string
  roles: Role[]
  emergencyAdmin: string
  offlineDays: string
}

function toValues({ provider, work_account_roles: roles, emergency_admin_id: admin, pin_offline_days: days }: Settings): Values {
  return {
    hasProvider: !!provider, issuer: provider?.issuer ?? '', clientId: provider?.client_id ?? '', clientSecret: '',
    roles, emergencyAdmin: admin ?? '', offlineDays: String(days),
  }
}

function toChange(values: Values): SignInSettingsChange {
  const { hasProvider, roles } = values
  const secret = values.clientSecret.trim()
  return {
    provider: hasProvider ? { issuer: values.issuer.trim(), client_id: values.clientId.trim(), ...(secret && { client_secret: secret }) } : null,
    work_account_roles: hasProvider ? roles : [],
    emergency_admin_id: hasProvider && roles.length > 0 ? values.emergencyAdmin : null,
    pin_offline_days: Number(values.offlineDays),
  }
}

function SettingsForm({ saved: first, users }: { saved: Settings; users: User[] }) {
  const notify = useNotify()
  const [saved, setSaved] = useState(first)
  const { register, handleSubmit, reset, control, formState: { errors, isDirty } } = useForm<Values>({ defaultValues: toValues(first) })
  const [hasProvider, issuer, roles] = useWatch({ control, name: ['hasProvider', 'issuer', 'roles'] })
  const save = useSave({
    save: (values: Values) => call(saveSignInSettings(toChange(values))),
    refresh: ['meta'], // which says whether the sign-in page offers work accounts
    onSaved: () => notify({ tone: 'success', text: t('sign_in_settings.saved') }),
  })
  const submit = handleSubmit((values) => save.mutate(values, {
    onSuccess: (answer) => {
      setSaved(answer)
      reset(toValues(answer))
    },
  }))
  // The server sends the secret only to the provider that it was saved for.
  const keepsSecret = saved.provider?.issuer === issuer.trim()
  const badAdmin = hasCode(save.error, 'emergency_admin')
  const admins = users.filter((user) => user.active && user.roles.includes('admin')).map((user) => ({ value: user.id, label: user.name }))
  return (
    <div className="card settings">
      <Form onSubmit={submit} submit={t('form.save')} busy={save.isPending} error={badAdmin ? undefined : save.error}>
        <h2>{t('sign_in_settings.work_accounts')}</h2>
        <p className="hint">{t('sign_in_settings.work_accounts_text')}</p>
        <CheckboxField label={t('sign_in_settings.use_provider')} {...register('hasProvider')} />
        {hasProvider && (
          <>
            <TextField label={t('sign_in_settings.redirect_uri')} hint={t('sign_in_settings.redirect_uri_hint')} readOnly value={saved.redirect_uri} onFocus={(event) => event.target.select()} />
            <TextField
              label={t('sign_in_settings.issuer')} hint={t('sign_in_settings.issuer_hint')} type="url" maxLength={500} autoComplete="off" error={errors.issuer?.message}
              {...register('issuer', { validate: (value) => /^https:\/\/\S+$/.test(value.trim()) || t('sign_in_settings.issuer_invalid') })}
            />
            <TextField
              label={t('sign_in_settings.client_id')} maxLength={500} autoComplete="off" error={errors.clientId?.message}
              {...register('clientId', { validate: isFilled })}
            />
            <TextField
              label={t('sign_in_settings.client_secret')} hint={keepsSecret ? t('sign_in_settings.client_secret_hint') : undefined}
              type="password" maxLength={1000} autoComplete="off" error={errors.clientSecret?.message}
              {...register('clientSecret', { validate: (value) => keepsSecret || isFilled(value) })}
            />
            <CheckboxGroup
              label={t('sign_in_settings.roles')} hint={t('sign_in_settings.roles_hint')}
              options={Object.values(Role).map((value) => ({ value, label: t(`role.${value}`) }))} {...register('roles')}
            />
            {roles.length > 0 && (
              <SelectField
                label={t('sign_in_settings.emergency_admin')} hint={t('sign_in_settings.emergency_admin_hint')} options={admins}
                error={errors.emergencyAdmin?.message ?? (badAdmin ? t('sign_in_settings.emergency_admin_invalid') : undefined)}
                {...register('emergencyAdmin', { required: t('form.choose') })}
              />
            )}
          </>
        )}
        <h2>{t('sign_in_settings.pins')}</h2>
        <p className="hint">{t('sign_in_settings.pins_text')}</p>
        <TextField
          label={t('sign_in_settings.offline_days')} hint={t('sign_in_settings.offline_days_hint')} inputMode="numeric" maxLength={2} autoComplete="off"
          error={errors.offlineDays?.message}
          {...register('offlineDays', { validate: (value) => (/^\d+$/.test(value.trim()) && Number(value) <= maxDays) || t('sign_in_settings.offline_days_invalid') })}
        />
      </Form>
      <LeaveGuard unsaved={isDirty} />
    </div>
  )
}
