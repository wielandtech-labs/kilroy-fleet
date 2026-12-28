// SPDX-License-Identifier: Apache-2.0
import { useState } from 'react'
import { Button, Field, Heading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useUnsent } from '../components/Outbox'
import { SyncStatus } from '../components/SyncStatus'
import { useTask } from '../components/useTask'
import { ApiError, NoAnswerError } from '../server/send'
import { useSession } from '../session/context'
import { confirmOtherServer } from '../session/leave'
import { countedText, text } from '../text'

function describe(error: unknown): string {
  if (error instanceof NoAnswerError) return text('sign_in.no_connection')
  if (error instanceof ApiError && error.code === 'invalid_credentials') return text('sign_in.wrong')
  if (error instanceof ApiError && error.code === 'too_many_attempts') {
    return countedText('sign_in.too_many', Math.max(1, Math.ceil((error.retryAfterSeconds ?? 60) / 60)))
  }
  return text('something_wrong')
}

export default function SignIn() {
  const { session, state } = useSession()
  const [email, setEmail] = useState(state.account?.user.email ?? '')
  const [password, setPassword] = useState('')
  const { waiting, attention } = useUnsent()
  const { busy, problem, run } = useTask(describe)

  const signIn = () => void run(() => session.signIn(email.trim(), password))
  const useOtherServer = () =>
    confirmOtherServer(waiting + attention, state.server?.organizationName ?? '', () => void run(() => session.forgetServer()))

  return (
    <Screen>
      <Heading>{text('sign_in.title')}</Heading>
      {state.account !== null && <Notice>{text('sign_in.again')}</Notice>}
      <Field
        label={text('sign_in.email')}
        value={email}
        onChangeText={setEmail}
        keyboardType="email-address"
        autoComplete="email"
        autoCapitalize="none"
        autoCorrect={false}
      />
      <Field
        label={text('sign_in.password')}
        value={password}
        onChangeText={setPassword}
        onSubmitEditing={signIn}
        secureTextEntry
        autoComplete="current-password"
        autoCapitalize="none"
        autoCorrect={false}
        returnKeyType="go"
      />
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text('sign_in.submit')} onPress={signIn} busy={busy} />
      <Paragraph quiet>{text('sign_in.forgot')}</Paragraph>
      <SyncStatus />
      <Button label={text('sign_in.other_server')} onPress={useOtherServer} secondary />
    </Screen>
  )
}
