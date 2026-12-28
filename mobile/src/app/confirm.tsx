// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { Button, Heading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useTask } from '../components/useTask'
import { useSession } from '../session/context'
import { text } from '../text'

export default function Confirm() {
  const { session, state } = useSession()
  const router = useRouter()
  const { busy, problem, run } = useTask()
  return (
    <Screen>
      <Heading>{text('confirm.title')}</Heading>
      <Notice>{`${state.proposed?.organizationName ?? ''}\n${state.proposed?.url ?? ''}`}</Notice>
      <Paragraph>{text('confirm.text')}</Paragraph>
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text('confirm.yes')} onPress={() => void run(() => session.confirmServer())} busy={busy} />
      <Button label={text('confirm.no')} onPress={() => (router.canGoBack() ? router.back() : router.replace('/connect'))} secondary />
    </Screen>
  )
}
