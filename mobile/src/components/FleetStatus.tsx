// SPDX-License-Identifier: Apache-2.0
import { useFleet } from '../fleet/context'
import { useSession } from '../session/context'
import { countedText, text } from '../text'
import { Paragraph, Problem } from './ui'

/** Shows what is on the phone and how old it is, in the phone's own time zone. */
export function FleetStatus() {
  const { state } = useFleet()
  const { state: session } = useSession()
  return (
    <>
      {state.loaded && state.syncedAt === null && (
        <Paragraph>{state.syncing ? text('fleet.first') : text('fleet.none')}</Paragraph>
      )}
      {state.syncedAt !== null && (
        <Paragraph>
          {countedText('fleet.vehicles', state.vehicles)}
          {'\n'}
          {text('fleet.synced', {
            time: state.syncedAt.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }),
          })}
        </Paragraph>
      )}
      {/* Without a connection, the indicator already says why. */}
      {state.failed && session.connection === 'connected' && <Problem>{text('fleet.failed')}</Problem>}
    </>
  )
}
