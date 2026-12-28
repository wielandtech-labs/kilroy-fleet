// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { Button, Heading, Paragraph, Problem, Screen } from '../components/ui'
import { FleetStatus } from '../components/FleetStatus'
import { SyncStatus } from '../components/SyncStatus'
import { useTask } from '../components/useTask'
import { useFleet } from '../fleet/context'
import { useSession } from '../session/context'
import { confirmSignOut } from '../session/leave'
import { appVersion } from '../session/session'
import { text } from '../text'

export default function Home() {
  const { session, state } = useSession()
  const router = useRouter()
  const { fleet, state: fleetState } = useFleet()
  const { busy, problem, run } = useTask()
  const refresh = async () => {
    await Promise.all([session.check(), fleet.sync()])
  }
  return (
    <Screen onRefresh={refresh}>
      <SyncStatus />
      <Heading>{text('home.title')}</Heading>
      <FleetStatus />
      {fleetState.vehicles > 0 && <Button label={text('vehicles.open')} onPress={() => router.push('/vehicles')} />}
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
