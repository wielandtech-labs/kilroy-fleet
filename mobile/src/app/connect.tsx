// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useState } from 'react'
import { Button, Field, Heading, Paragraph, Problem, Screen } from '../components/ui'
import { useTask } from '../components/useTask'
import { parseAddress } from '../server/address'
import { useSession } from '../session/context'
import { text } from '../text'

export default function Connect() {
  const { session } = useSession()
  const router = useRouter()
  const [typed, setTyped] = useState('')
  const { busy, problem, run } = useTask()

  const connect = () =>
    void run(async () => {
      const address = parseAddress(typed)
      const result = 'problem' in address ? address.problem : await session.find(address.url)
      if (result === 'found') router.push('/confirm')
      else if (result !== 'stopped') return text(`connect_problem.${result}`)
    })

  return (
    <Screen>
      <Heading>{text('connect.title')}</Heading>
      <Paragraph>{text('connect.intro')}</Paragraph>
      <Button label={text('connect.scan')} onPress={() => router.push('/scan')} disabled={busy} />
      <Field
        label={text('connect.address')}
        hint={text('connect.address_hint')}
        value={typed}
        onChangeText={setTyped}
        onSubmitEditing={connect}
        keyboardType="url"
        autoCapitalize="none"
        autoCorrect={false}
        returnKeyType="go"
      />
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text('connect.submit')} onPress={connect} busy={busy} secondary />
    </Screen>
  )
}
