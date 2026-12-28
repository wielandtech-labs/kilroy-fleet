// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useEffect, useRef, useState } from 'react'
import { QrCamera } from '../components/QrCamera'
import { Button, Paragraph, Problem, Screen } from '../components/ui'
import { parseEnrollmentCode } from '../server/address'
import { useSession } from '../session/context'
import { text } from '../text'

export default function Scan() {
  const { session } = useSession()
  const router = useRouter()
  const [checking, setChecking] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  // The camera reports the same code many times a second.
  const handled = useRef(false)

  useEffect(() => () => session.stopFinding(), [session])

  const onCode = async (code: string) => {
    if (handled.current) return
    handled.current = true
    setChecking(true)
    try {
      const address = parseEnrollmentCode(code)
      if ('problem' in address && address.problem === 'bad_address') {
        setProblem(text('scan.not_enrollment'))
        return
      }
      const result = 'problem' in address ? address.problem : await session.find(address.url)
      if (result === 'found') router.replace('/confirm')
      else if (result !== 'stopped') setProblem(text(`connect_problem.${result}`))
    } catch {
      setProblem(text('something_wrong'))
    } finally {
      setChecking(false)
    }
  }

  const scanAgain = () => {
    handled.current = false
    setProblem(null)
  }

  return (
    <Screen>
      {problem === null ? (
        <>
          <Paragraph>{checking ? text('scan.checking') : text('scan.intro')}</Paragraph>
          <QrCamera why={text('scan.need_camera')} onCode={(code) => void onCode(code)} />
        </>
      ) : (
        <>
          <Problem>{problem}</Problem>
          <Button label={text('scan.again')} onPress={scanAgain} />
        </>
      )}
    </Screen>
  )
}
