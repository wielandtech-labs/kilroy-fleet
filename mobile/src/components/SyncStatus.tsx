// SPDX-License-Identifier: Apache-2.0
import { Pressable, StyleSheet, Text, View } from 'react-native'
import { useFleet, useQueue } from '../fleet/context'
import { useSession } from '../session/context'
import type { Unsent } from '../sending/outbox'
import type { State } from '../session/session'
import { countedText, text } from '../text'
import { useUnsent } from './Outbox'
import { themed, touchHeight } from './theme'

function describe(connection: State['connection'], unsent: number): string {
  if (connection === 'unknown') return text('sync.unknown')
  if (connection === 'offline') return unsent === 0 ? text('sync.offline') : countedText('sync.offline_unsent', unsent)
  return unsent === 0 ? text('sync.connected') : countedText('sync.connected_unsent', unsent)
}

/** What needs attention is not waiting to be sent, so it has its own sentence. */
function describeAll(connection: State['connection'], { waiting, attention }: Unsent): string {
  if (attention === 0) return describe(connection, waiting)
  return `${describe(connection, waiting)}\n${countedText('sync.attention', attention)}`
}

/** Shows whether the server answers and how much is unsent. Press it to look again and sync. */
export function SyncStatus() {
  const { session, state } = useSession()
  const { fleet } = useFleet()
  const { queue } = useQueue()
  const unsent = useUnsent()
  const styles = useStyles()
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityHint={text('sync.check')}
      onPress={() => {
        void session.check().then(() => queue.send())
        void fleet.sync()
      }}
      style={({ pressed }) => [styles.bar, pressed && styles.pressed]}
    >
      <View style={[styles.dot, state.connection === 'connected' && unsent.waiting + unsent.attention === 0 && styles.filled]} />
      <Text accessibilityLiveRegion="polite" style={styles.text}>
        {describeAll(state.connection, unsent)}
      </Text>
    </Pressable>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    bar: {
      minHeight: touchHeight,
      flexDirection: 'row',
      alignItems: 'center',
      gap: 12,
      padding: 14,
      borderRadius: 8,
      borderWidth: 1,
      borderColor: colors.border,
    },
    pressed: { opacity: 0.7 },
    dot: { width: 14, height: 14, borderRadius: 7, borderWidth: 3, borderColor: colors.action },
    filled: { backgroundColor: colors.action },
    text: { flex: 1, fontSize: 16, lineHeight: 23, color: colors.text },
  }),
)
