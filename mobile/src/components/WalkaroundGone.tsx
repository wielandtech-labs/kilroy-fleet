// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { text } from '../text'
import { useOutbox } from './Outbox'
import { Button, Paragraph, Screen } from './ui'

/** For a walkaround that is not open any more: it was deleted, or signed just before the app was closed. */
export function WalkaroundGone({ id }: { id: string }) {
  const router = useRouter()
  const signed = useOutbox().data?.some(({ kind, walkaroundId }) => kind === 'inspection' && walkaroundId === id)
  return (
    <Screen>
      <Paragraph>{text(signed ? 'walkaround.signed' : 'walkaround.gone')}</Paragraph>
      {signed && (
        <Button
          label={text('home.outbox')}
          onPress={() => {
            router.dismissTo('/home')
            router.push({ pathname: '/outbox', params: { signed: id } })
          }}
        />
      )}
    </Screen>
  )
}
