// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import { OutboxEntry, useOutbox } from '../components/Outbox'
import { Button, Loading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useQueue } from '../fleet/context'
import { itemState } from '../sending/outbox'
import { useSession } from '../session/context'
import { text } from '../text'

/** The signed inspections and reviews of a driver. Right after signing, `signed` is the walkaround, and it says that it is saved. */
export default function Outbox() {
  const { signed } = useLocalSearchParams<{ signed?: string }>()
  const router = useRouter()
  const { session } = useSession()
  const { queue } = useQueue()
  const { data: items, failed } = useOutbox()
  if (items === undefined && !failed) return <Loading />
  const refresh = async () => {
    await session.check()
    await queue.send()
  }
  const justSigned = items?.filter(({ walkaroundId }) => walkaroundId === signed) ?? []
  const allSent = justSigned.every((item) => itemState(item) === 'sent')
  return (
    <Screen onRefresh={refresh}>
      {failed && <Problem>{text('vehicles.failed')}</Problem>}
      {justSigned.length > 0 && <Notice>{text(allSent ? 'sending.all_sent' : 'sending.saved')}</Notice>}
      {items?.length === 0 && <Paragraph>{text('sending.none')}</Paragraph>}
      {items?.map((item) => <OutboxEntry key={item.id} item={item} />)}
      {!!items?.length && <Paragraph quiet>{text('sending.kept')}</Paragraph>}
      <Button label={text('sending.home')} onPress={() => router.dismissTo('/home')} secondary />
    </Screen>
  )
}
