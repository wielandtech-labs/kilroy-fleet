// SPDX-License-Identifier: Apache-2.0
import { Button, Heading, Paragraph, Screen } from '../components/ui'
import { useTask } from '../components/useTask'
import { useSession } from '../session/context'
import { appVersion } from '../session/session'
import { text } from '../text'

export default function Update() {
  const { session, state } = useSession()
  const { busy, run } = useTask()
  return (
    <Screen>
      <Heading>{text('update.title')}</Heading>
      <Paragraph>{text('update.text')}</Paragraph>
      {state.server === null ? (
        <Button label={text('sign_in.other_server')} onPress={() => void run(() => session.forgetServer())} busy={busy} />
      ) : (
        <>
          <Paragraph>{text('update.kept')}</Paragraph>
          <Button label={text('update.again')} onPress={() => void run(() => session.check())} busy={busy} />
        </>
      )}
      <Paragraph quiet>{text('home.version', { version: appVersion })}</Paragraph>
    </Screen>
  )
}
