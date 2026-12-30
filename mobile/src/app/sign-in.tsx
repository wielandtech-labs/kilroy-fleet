// SPDX-License-Identifier: Apache-2.0
import { useEffect, useState } from 'react'
import { PinSignIn } from '../components/PinSignIn'
import { Button, Field, Heading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useUnsent } from '../components/Outbox'
import { SyncStatus } from '../components/SyncStatus'
import { useTask } from '../components/useTask'
import { ApiError, NoAnswerError } from '../server/send'
import { useSession } from '../session/context'
import { confirmOtherServer } from '../session/leave'
import { listen, openBrowser, WorkAccountError } from '../session/workAccount'
import { countedText, text } from '../text'

function describe(error: unknown): string {
  if (error instanceof NoAnswerError) return text('sign_in.no_connection')
  if (error instanceof ApiError && error.code === 'invalid_credentials') return text('sign_in.wrong')
  if (error instanceof ApiError && error.code === 'too_many_attempts') {
    return countedText('sign_in.too_many', Math.max(1, Math.ceil((error.retryAfterSeconds ?? 60) / 60)))
  }
  if (error instanceof ApiError && error.code === 'work_account_required') return text('sign_in.work_account_required')
  return text('something_wrong')
}

function describeWorkAccount(error: unknown): string {
  if (error instanceof NoAnswerError) return text('sign_in.no_connection')
  // The server knows the code no more.
  const problem = error instanceof WorkAccountError ? error.problem : error instanceof ApiError ? 'expired' : 'failed'
  switch (problem) {
    case 'not_available':
    case 'provider_unreachable':
    case 'cancelled':
    case 'expired':
    case 'email_not_verified':
    case 'no_account':
    case 'too_many_attempts':
      return text(`work_account.${problem}`)
    default:
      return text('work_account.failed')
  }
}

export default function SignIn() {
  const { session, state } = useSession()
  const [email, setEmail] = useState(state.account?.user.email ?? '')
  const [password, setPassword] = useState('')
  const { waiting, attention } = useUnsent()
  const { busy, problem, run } = useTask(describe)
  const [usesEmail, setUsesEmail] = useState(!state.pinsWork || (state.account !== null && state.account.code === undefined))
  const [hadPins] = useState(state.pinsWork)
  const workAccount = useTask(describeWorkAccount)

  const { run: runWorkAccount } = workAccount
  useEffect(() => listen((answer) => void runWorkAccount(() => session.finishWorkAccount(answer))))
  const openWorkAccount = async () => {
    let address: string | undefined
    await runWorkAccount(async () => void (address = await session.startWorkAccount()))
    if (address === undefined) return
    // Outside the task, because the answer starts another one.
    openBrowser(address).catch(() => void runWorkAccount(() => session.finishWorkAccount({ problem: 'failed' })))
  }

  const signIn = () => void run(() => session.signIn(email.trim(), password))
  const useOtherServer = () =>
    confirmOtherServer(waiting + attention, state.server?.organizationName ?? '', () => void run(() => session.forgetServer()))

  return (
    <Screen>
      <Heading>{text('sign_in.title')}</Heading>
      {state.account !== null && <Notice>{text('sign_in.again')}</Notice>}
      {hadPins && !state.pinsWork && <Problem>{text('pin.not_set_up')}</Problem>}
      {state.pinsWork && !usesEmail && <PinSignIn />}
      {(usesEmail || !state.pinsWork) && (
        <>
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
        </>
      )}
      {state.server?.workAccounts && (
        <Button label={text('sign_in.work_account')} onPress={() => void openWorkAccount()} busy={workAccount.busy} secondary />
      )}
      {workAccount.problem !== null && <Problem>{workAccount.problem}</Problem>}
      {state.pinsWork && (
        <Button label={text(usesEmail ? 'sign_in.use_pin' : 'sign_in.use_email')} onPress={() => setUsesEmail(!usesEmail)} secondary />
      )}
      <SyncStatus />
      <Button label={text('sign_in.other_server')} onPress={useOtherServer} secondary />
    </Screen>
  )
}
