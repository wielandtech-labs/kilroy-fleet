// SPDX-License-Identifier: Apache-2.0
import { CameraView } from 'expo-camera'
import { useState } from 'react'
import { StyleSheet } from 'react-native'
import { text } from '../text'
import { CameraAccess } from './CameraAccess'
import { Problem } from './ui'

/** Reads QR codes with the camera. It reports the same code many times a second. */
export function QrCamera({ why, onCode }: { why: string; onCode: (code: string) => void }) {
  const [failed, setFailed] = useState(false)
  if (failed) return <Problem>{text('camera.failed')}</Problem>
  return (
    <CameraAccess why={why}>
      <CameraView
        style={styles.camera}
        barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
        onBarcodeScanned={({ data }) => onCode(data)}
        onMountError={() => setFailed(true)}
      />
    </CameraAccess>
  )
}

const styles = StyleSheet.create({ camera: { flex: 1 } })
