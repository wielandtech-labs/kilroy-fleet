// SPDX-License-Identifier: Apache-2.0
import { useState } from 'react'
import { StyleSheet, Text, View } from 'react-native'
import { useFleet, useFleetData, useQueue } from '../fleet/context'
import { clearRefusals, countUnsent, itemState, loadOutbox, type OutboxItem, type Refusal } from '../sending/outbox'
import { shareDiagnostic } from '../sending/diagnostic'
import { useSession } from '../session/context'
import { countedText, text } from '../text'
import { themed } from './theme'
import { localTime } from './time'
import { Button, Paragraph, Problem } from './ui'
import { useTask } from './useTask'

/** The signed inspections and reviews of the signed-in driver. */
export function useOutbox() {
  const user = useSession().state.account?.user.id ?? ''
  return useFleetData(`outbox ${user}`, (database) => loadOutbox(database, user))
}

/** How much is unsent of the signed-in driver or, when nobody is, of everyone who used this phone. */
export function useUnsent() {
  const user = useSession().state.account?.user.id ?? null
  const { data } = useFleetData(`unsent ${user}`, (database) => countUnsent(database, user))
  return data ?? { waiting: 0, attention: 0 }
}

const reasons = {
  inspection_unfinished: 'refused.inspection_unfinished',
  inspection_differs: 'refused.inspection_differs',
  vehicle_already_inspected: 'refused.vehicle_already_inspected',
  walkaround_taken: 'refused.walkaround_taken',
  not_found: 'refused.not_found',
  forbidden: 'refused.forbidden',
} as const

const reviewReasons = {
  review_differs: 'refused_review.review_differs',
  not_found: 'refused_review.not_found',
  forbidden: 'refused_review.forbidden',
} as const

function describe(kind: OutboxItem['kind'], { code }: Refusal): string {
  if (kind === 'review') {
    const key = code in reviewReasons ? reviewReasons[code as keyof typeof reviewReasons] : undefined
    return key === undefined ? text('refused_review.other', { code }) : text(key)
  }
  const key = code in reasons ? reasons[code as keyof typeof reasons] : undefined
  return key === undefined ? text('refused.other', { code }) : text(key)
}

/** One signed inspection or review, with how far it is on its way to the server. */
export function OutboxEntry({ item }: { item: OutboxItem }) {
  const styles = useStyles()
  const { session } = useSession()
  const { fleet } = useFleet()
  const { queue, state: queueState } = useQueue()
  const [shareFailed, setShareFailed] = useState(false)
  const { busy, problem, run } = useTask()
  const state = queueState.sending === item.id ? 'sending' : itemState(item)
  const onlyPhotos = state === 'waiting' && item.sentAt !== null
  const refusedPhotos = item.photos.filter(({ refusal }) => refusal !== null).length

  const share = () => {
    setShareFailed(false)
    void shareDiagnostic(item, session.getState()).catch(() => setShareFailed(true))
  }
  const retry = () =>
    run(async () => {
      await fleet.write((database) => clearRefusals(database, item.id))
      void queue.send()
    })

  return (
    <View style={[styles.item, state === 'attention' && styles.attention]}>
      <Text accessibilityRole="header" style={styles.unit}>
        {item.kind === 'review'
          ? text('sending.review', { unit: item.unitNumber })
          : text('sending.item', { unit: item.unitNumber, type: text(`type.${item.type}`) })}
      </Text>
      <Paragraph quiet>{text('sending.signed', { time: localTime(item.signedAt) })}</Paragraph>
      <Text accessibilityLiveRegion="polite" style={styles.state}>
        {state === 'sent' ? text('sending.sent', { time: localTime(item.sentAt!) }) : text(onlyPhotos ? 'sending.waiting_photos' : `sending.${state}`)}
      </Text>
      {state === 'attention' && (
        <>
          {item.refusal !== null && <Problem>{describe(item.kind, item.refusal)}</Problem>}
          {refusedPhotos > 0 && (
            <Problem>{countedText(item.sentAt === null ? 'refused.photos' : 'refused.only_photos', refusedPhotos)}</Problem>
          )}
          <Paragraph>{text('sending.share_hint')}</Paragraph>
          {(shareFailed || problem !== null) && <Problem>{problem ?? text('sending.share_failed')}</Problem>}
          <Button label={text('sending.share_for', { unit: item.unitNumber })} onPress={share} />
          <Button label={text('sending.retry', { unit: item.unitNumber })} onPress={() => void retry()} busy={busy} secondary />
        </>
      )}
    </View>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    item: { gap: 12, padding: 16, borderRadius: 8, borderWidth: 1, borderColor: colors.border },
    attention: { borderWidth: 2, borderColor: colors.problem },
    unit: { fontSize: 20, lineHeight: 28, fontWeight: '700', color: colors.text },
    state: { fontSize: 18, lineHeight: 26, fontWeight: '600', color: colors.text },
  }),
)
