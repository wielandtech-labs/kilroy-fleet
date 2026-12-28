// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { useLocation, useNavigate } from 'react-router'
import { resetPassword } from '../api/client.gen.ts'
import { call } from '../api/errors.ts'
import { Form, TextField } from '../components/Form.tsx'
import { useNotify } from '../components/Notifications.tsx'
import Plain from '../shell/Plain.tsx'
import { t } from '../text/index.ts'

/** Where a password link leads. Browsers do not send the part after #, which holds the token. */
export default function ResetPassword() {
  const token = new URLSearchParams(useLocation().hash.slice(1)).get('token')
  if (!token) return <Plain title={t('reset.no_token')}><p>{t('reset.no_token_text')}</p></Plain>
  return <ResetForm key={token} token={token} />
}

function ResetForm({ token }: { token: string }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm<{ password: string; repeat: string }>()
  const send = useMutation({
    mutationFn: (password: string) => call(resetPassword({ token, new_password: password })),
    onSuccess: async () => {
      // The new password ended the user's sessions, perhaps the one in this browser.
      await client.resetQueries({ queryKey: ['session'] })
      notify({ tone: 'success', text: t('reset.done') })
      await navigate('/', { replace: true })
    },
  })
  return (
    <Plain title={t('reset.title')}>
      <Form onSubmit={handleSubmit(({ password }) => send.mutate(password))} submit={t('reset.submit')} busy={send.isPending} error={send.error}>
        <TextField
          label={t('reset.password')} hint={t('reset.password_hint')} type="password" autoComplete="new-password" error={errors.password?.message}
          {...register('password', { required: t('form.required'), validate: (value) => isPasswordLength(value) || t('form.password_length') })}
        />
        <TextField
          label={t('reset.repeat')} type="password" autoComplete="new-password" error={errors.repeat?.message}
          {...register('repeat', { validate: (value, { password }) => value === password || t('form.password_repeat') })}
        />
      </Form>
    </Plain>
  )
}

/** The server's rule. It counts whole characters, where .length counts most emoji as two. */
function isPasswordLength(password: string): boolean {
  const { length } = [...password]
  return length >= 12 && length <= 128
}
