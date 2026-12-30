// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useState } from 'react'
import { Button, Field, Heading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useTask } from '../components/useTask'
import { NoAnswerError } from '../server/send'
import { useSession } from '../session/context'
import { deviceName } from '../session/session'
import { text } from '../text'

/** Lets an admin turn this phone into one that drivers share, each with their own PIN. */
export default function SetUpPins() {
  const { session, state } = useSession()
  const router = useRouter()
  const [name, setName] = useState(deviceName)
  const { busy, problem, run } = useTask((error) => text(error instanceof NoAnswerError ? 'sign_in.no_connection' : 'something_wrong'))
  const setUp = () =>
    void run(async () => (name.trim() === '' ? text('set_up_pins.name_missing') : session.setUpPins(name.trim())))
  if (state.pinsWork) {
    return (
      <Screen>
        <Notice>{text('set_up_pins.done')}</Notice>
        <Paragraph>{text('set_up_pins.next')}</Paragraph>
        <Button label={text('sending.home')} onPress={() => router.dismissTo('/home')} />
      </Screen>
    )
  }
  return (
    <Screen>
      <Heading>{text('set_up_pins.title')}</Heading>
      <Paragraph>{text('set_up_pins.text')}</Paragraph>
      <Field label={text('set_up_pins.name')} hint={text('set_up_pins.name_hint')} value={name} onChangeText={setName} maxLength={200} />
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text('set_up_pins.submit')} onPress={setUp} busy={busy} />
    </Screen>
  )
}
