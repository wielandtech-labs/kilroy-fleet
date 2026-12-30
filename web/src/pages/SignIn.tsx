// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { useLocation } from 'react-router'
import { signIn, type Credentials } from '../api/client.gen.ts'
import { call } from '../api/errors.ts'
import { Form, TextField } from '../components/Form.tsx'
import { setUser, useMeta } from '../session.ts'
import Plain from '../shell/Plain.tsx'
import { t } from '../text/index.ts'
import { useWorkAccountProblem, workAccountUrl } from '../workAccount.ts'

export default function SignIn() {
  const client = useQueryClient()
  const { pathname, search } = useLocation()
  const problem = useWorkAccountProblem()
  const { data: meta } = useMeta()
  const { register, handleSubmit, formState: { errors } } = useForm<Credentials>()
  const send = useMutation({
    mutationFn: (credentials: Credentials) => call(signIn(credentials)),
    onSuccess: ({ user }) => setUser(client, user),
  })
  return (
    <Plain title={t('sign_in.title')}>
      {problem && !send.error && <p className="form-error" role="alert">{problem}</p>}
      {meta?.work_accounts && (
        <>
          <a className="button wide" href={workAccountUrl(pathname + search)}>{t('sign_in.work_account')}</a>
          <p className="or">{t('sign_in.or')}</p>
        </>
      )}
      <Form onSubmit={handleSubmit((values) => send.mutate(values))} submit={t('sign_in.submit')} busy={send.isPending} error={send.error}>
        <TextField
          label={t('sign_in.email')} type="email" autoComplete="username" error={errors.email?.message}
          {...register('email', { required: t('form.required') })}
        />
        <TextField
          label={t('sign_in.password')} type="password" autoComplete="current-password" error={errors.password?.message}
          {...register('password', { required: t('form.required') })}
        />
      </Form>
      <p className="hint">{t('sign_in.forgot')}</p>
    </Plain>
  )
}
