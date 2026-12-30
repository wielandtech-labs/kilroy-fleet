// SPDX-License-Identifier: Apache-2.0
import { useState } from 'react'
import { ApiError, NoAnswerError } from '../server/send'
import { useSession } from '../session/context'
import { OfflinePinError } from '../session/pin'
import { countedText, text } from '../text'
import { Button, Field, Heading, Paragraph, Problem } from './ui'
import { useTask } from './useTask'

function describe(error: unknown): string {
  if (error instanceof OfflinePinError) return text(error.reason === 'wrong' ? 'pin.wrong' : 'pin.needs_connection')
  if (error instanceof NoAnswerError) return text('pin.new_no_answer')
  if (!(error instanceof ApiError)) return text('something_wrong')
  switch (error.code) {
    case 'invalid_credentials':
      return text('pin.wrong')
    case 'too_many_attempts':
      return countedText('sign_in.too_many', Math.max(1, Math.ceil((error.retryAfterSeconds ?? 60) / 60)))
    case 'pin_expired':
      return text('pin.expired')
    case 'work_account_required':
      return text('sign_in.work_account_required')
    case 'bad_request':
      return text('pin.new_refused')
    default:
      return text('something_wrong')
  }
}

/** The form for a driver code and PIN. The first time, the driver also chooses their own PIN. */
export function PinSignIn() {
  const { session, state } = useSession()
  const [code, setCode] = useState(state.account?.code ?? '')
  const [pin, setPin] = useState('')
  const [choosing, setChoosing] = useState(false)
  const [newPin, setNewPin] = useState('')
  const [repeated, setRepeated] = useState('')
  const { busy, problem, run } = useTask(describe)

  const signIn = () =>
    void run(async () => {
      try {
        await session.signInWithPin(code, pin)
      } catch (error) {
        if (!(error instanceof ApiError) || error.code !== 'pin_change_needed') throw error
        setChoosing(true)
      }
    })
  const choose = () =>
    void run(async () => {
      if (!/^\d{6,10}$/.test(newPin)) return text('pin.new_refused')
      if (newPin !== repeated) return text('pin.different')
      await session.signInWithPin(code, pin, newPin)
    })
  const startAgain = () => {
    setChoosing(false)
    setPin('')
    setNewPin('')
    setRepeated('')
  }

  const digits = { keyboardType: 'number-pad', secureTextEntry: true, autoComplete: 'off', maxLength: 10 } as const
  if (choosing) {
    return (
      <>
        <Heading>{text('pin.choose')}</Heading>
        <Paragraph>{text('pin.choose_text')}</Paragraph>
        <Field label={text('pin.new')} hint={text('pin.new_hint')} value={newPin} onChangeText={setNewPin} {...digits} />
        <Field label={text('pin.repeat')} value={repeated} onChangeText={setRepeated} onSubmitEditing={choose} {...digits} />
        {problem !== null && <Problem>{problem}</Problem>}
        <Button label={text('pin.save')} onPress={choose} busy={busy} />
        <Button label={text('pin.back')} onPress={startAgain} disabled={busy} secondary />
      </>
    )
  }
  return (
    <>
      <Field
        label={text('pin.code')}
        value={code}
        onChangeText={setCode}
        autoComplete="off"
        autoCapitalize="characters"
        autoCorrect={false}
        maxLength={20}
      />
      <Field label={text('pin.pin')} value={pin} onChangeText={setPin} onSubmitEditing={signIn} {...digits} />
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text('sign_in.submit')} onPress={signIn} busy={busy} />
      <Paragraph quiet>{text('pin.forgot')}</Paragraph>
    </>
  )
}
