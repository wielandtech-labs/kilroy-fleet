// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { Button, Heading, Loading, Paragraph, Problem, Screen } from '../components/ui'
import { FleetStatus } from '../components/FleetStatus'
import { useOutbox, useUnsent } from '../components/Outbox'
import { SyncStatus } from '../components/SyncStatus'
import { useTask } from '../components/useTask'
import { useFleet, useFleetData, useQueue } from '../fleet/context'
import { useSession } from '../session/context'
import { confirmSignOut } from '../session/leave'
import { appVersion, isAdmin } from '../session/session'
import { countedText, text } from '../text'
import { useDriver } from '../walkaround/context'
import { useRestorePlace } from '../walkaround/place'
import { loadWalkarounds } from '../walkaround/walkaround'

export default function Home() {
  const { session, state } = useSession()
  const router = useRouter()
  const { fleet, state: fleetState } = useFleet()
  const { busy, problem, run } = useTask()
  const user = useDriver()
  const walkarounds = useFleetData(`walkarounds ${user}`, (database) => loadWalkarounds(database, user))
  const { queue } = useQueue()
  const outbox = useOutbox()
  const { waiting, attention } = useUnsent()
  const restored = useRestorePlace()
  const refresh = async () => {
    await Promise.all([session.check().then(() => queue.send()), fleet.sync()])
  }
  // The work of a driver with a PIN is still sent after they sign out.
  const unsent = state.account?.code === undefined ? waiting + attention : 0
  const signOut = () => confirmSignOut(unsent, () => void run(() => session.signOut()))
  if (!restored) return <Loading />
  return (
    <Screen onRefresh={refresh}>
      <SyncStatus />
      {attention > 0 && <Problem>{countedText('home.attention', attention)}</Problem>}
      <Heading>{text('home.title')}</Heading>
      <FleetStatus />
      {fleetState.vehicles > 0 && <Button label={text('home.start')} onPress={() => router.push('/pick')} />}
      {walkarounds.failed && <Problem>{text('vehicles.failed')}</Problem>}
      {!!walkarounds.data?.length && <Heading>{text('home.unfinished')}</Heading>}
      {walkarounds.data?.map(({ id, type, unitNumbers }) => (
        <Button
          key={id}
          label={text('home.continue', { type: text(`type.${type}`), units: unitNumbers.join(', ') })}
          onPress={() => router.push({ pathname: '/walkaround', params: { id } })}
          secondary
        />
      ))}
      {!!outbox.data?.length && <Button label={text('home.outbox')} onPress={() => router.push('/outbox')} secondary />}
      {fleetState.vehicles > 0 && <Button label={text('vehicles.open')} onPress={() => router.push('/vehicles')} secondary />}
      {isAdmin(state) && fleetState.vehicles > 0 && (
        <Button label={text('tagging.title')} onPress={() => router.push('/tag-pick')} secondary />
      )}
      {isAdmin(state) && !state.pinsWork && (
        <Button label={text('set_up_pins.open')} onPress={() => router.push('/set-up-pins')} secondary />
      )}
      <Paragraph quiet>{text('home.signed_in', { name: state.account?.user.name ?? '' })}</Paragraph>
      {problem !== null && <Problem>{problem}</Problem>}
      <Button
        label={text('home.sign_out')}
        onPress={signOut}
        busy={busy}
        secondary
      />
      <Paragraph quiet>{state.server?.url}</Paragraph>
      <Paragraph quiet>{text('home.version', { version: appVersion })}</Paragraph>
    </Screen>
  )
}
