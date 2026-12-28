// SPDX-License-Identifier: Apache-2.0
import { CameraView, useCameraPermissions } from 'expo-camera'
import { useRouter } from 'expo-router'
import { useEffect, useRef, useState } from 'react'
import { AppState, Linking, StyleSheet, View } from 'react-native'
import { Button, Loading, Paragraph, Problem, Screen } from '../components/ui'
import { parseEnrollmentCode } from '../server/address'
import { useSession } from '../session/context'
import { text } from '../text'

export default function Scan() {
  const { session } = useSession()
  const router = useRouter()
  const [permission, requestPermission, readPermission] = useCameraPermissions()
  const [checking, setChecking] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  // The camera reports the same code many times a second.
  const handled = useRef(false)

  useEffect(() => () => session.stopFinding(), [session])

  // The driver may come back from the settings, where the camera can be allowed.
  useEffect(() => {
    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') void readPermission()
    })
    return () => subscription.remove()
  }, [readPermission])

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

  if (permission === null) return <Loading />
  if (!permission.granted) {
    return (
      <Screen>
        <Paragraph>{text('scan.need_camera')}</Paragraph>
        {permission.canAskAgain ? (
          <Button label={text('scan.allow')} onPress={() => void requestPermission()} />
        ) : (
          <Button label={text('scan.settings')} onPress={() => void Linking.openSettings()} />
        )}
      </Screen>
    )
  }
  return (
    <Screen>
      {problem === null ? (
        <>
          <Paragraph>{checking ? text('scan.checking') : text('scan.intro')}</Paragraph>
          <View style={styles.frame}>
            <CameraView
              style={styles.camera}
              barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
              onBarcodeScanned={({ data }) => void onCode(data)}
            />
          </View>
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

const styles = StyleSheet.create({
  frame: { aspectRatio: 1, borderRadius: 8, overflow: 'hidden', backgroundColor: '#000000' },
  camera: { flex: 1 },
})
