// SPDX-License-Identifier: Apache-2.0
import { Button, Heading, Paragraph, Problem, Screen } from '../components/ui'
import { SyncStatus } from '../components/SyncStatus'
import { useTask } from '../components/useTask'
import { useSession } from '../session/context'
import { confirmSignOut } from '../session/leave'
import { appVersion } from '../session/session'
import { text } from '../text'

export default function Home() {
  const { session, state } = useSession()
  const { busy, problem, run } = useTask()
  return (
    <Screen>
      <SyncStatus />
      <Heading>{text('home.title')}</Heading>
      <Paragraph>{text('home.empty')}</Paragraph>
      <Paragraph quiet>{text('home.signed_in', { name: state.account?.user.name ?? '' })}</Paragraph>
      {problem !== null && <Problem>{problem}</Problem>}
      <Button
        label={text('home.sign_out')}
        onPress={() => void confirmSignOut(() => void run(() => session.signOut()))}
        busy={busy}
        secondary
      />
      <Paragraph quiet>{state.server?.url}</Paragraph>
      <Paragraph quiet>{text('home.version', { version: appVersion })}</Paragraph>
    </Screen>
  )
}
