// SPDX-License-Identifier: Apache-2.0
import { useCameraPermissions } from 'expo-camera'
import { useIsFocused } from 'expo-router'
import { useEffect, type ReactNode } from 'react'
import { ActivityIndicator, AppState, Linking, StyleSheet, View } from 'react-native'
import { text } from '../text'
import { useColors } from './theme'
import { Button, Paragraph } from './ui'

/** Shows the camera in `children`, or asks for permission first. `why` says what it is for. */
export function CameraAccess({ why, children }: { why: string; children: ReactNode }) {
  const [permission, requestPermission, readPermission] = useCameraPermissions()
  const colors = useColors()
  // Screens below the current one stay in memory, and phones share the camera badly.
  const focused = useIsFocused()

  // The driver may come back from the settings, where the camera can be allowed.
  useEffect(() => {
    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') void readPermission()
    })
    return () => subscription.remove()
  }, [readPermission])

  if (permission === null) return <ActivityIndicator color={colors.action} accessibilityLabel={text('loading')} />
  if (!permission.granted) {
    return (
      <>
        <Paragraph>{why}</Paragraph>
        {permission.canAskAgain ? (
          <Button label={text('camera.allow')} onPress={() => void requestPermission()} />
        ) : (
          <Button label={text('camera.settings')} onPress={() => void Linking.openSettings()} />
        )}
      </>
    )
  }
  return <View style={styles.frame}>{focused && children}</View>
}

const styles = StyleSheet.create({
  frame: { aspectRatio: 1, borderRadius: 8, overflow: 'hidden', backgroundColor: '#000000' },
})
