// SPDX-License-Identifier: Apache-2.0
import { act, waitFor } from '@testing-library/react-native'

/** The cameras on the screen. Mock `expo-camera` with `mockCameraModule` to fill it. */
export const cameras: { onBarcodeScanned: (event: { data: string }) => void }[] = []

export function mockCameraModule() {
  const { useEffect } = jest.requireActual<typeof import('react')>('react')
  return {
    CameraView: ({ onBarcodeScanned }: (typeof cameras)[0]) => {
      useEffect(() => {
        const camera = { onBarcodeScanned }
        cameras.push(camera)
        return () => void cameras.splice(cameras.indexOf(camera), 1)
      })
      return null
    },
    useCameraPermissions: () => [{ granted: true, canAskAgain: true }, jest.fn(), jest.fn()],
  }
}

export async function scanQr(data: string) {
  await waitFor(() => expect(cameras).toHaveLength(1))
  await act(async () => cameras[0].onBarcodeScanned({ data }))
}
