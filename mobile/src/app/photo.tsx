// SPDX-License-Identifier: Apache-2.0
import { CameraView } from 'expo-camera'
import { useLocalSearchParams, useRouter } from 'expo-router'
import { useRef, useState } from 'react'
import { StyleSheet } from 'react-native'
import { CameraAccess } from '../components/CameraAccess'
import { Button, Loading, Paragraph, Problem, Screen } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useTask } from '../components/useTask'
import { useFleet } from '../fleet/context'
import { savePhoto } from '../photos/photos'
import { text } from '../text'
import { deletePhotoFile, useInspection } from '../walkaround/context'
import { newId } from '../walkaround/ids'
import { addPhoto, type PhotoOwner } from '../walkaround/walkaround'

/** Takes a photo of a defect, or of a zone without a readable tag. There is no way to the gallery. */
export default function Photo() {
  const { inspection: inspectionId, component: componentId, scan: scanId } = useLocalSearchParams<{
    inspection: string
    component?: string
    scan?: string
  }>()
  const router = useRouter()
  const isOpen = useIsOpen()
  const { fleet } = useFleet()
  const { data: inspection, failed } = useInspection(inspectionId)
  const camera = useRef<CameraView>(null)
  const [ready, setReady] = useState(false)
  const [broken, setBroken] = useState(false)
  const { busy, problem, run } = useTask(() => text('photo.failed'))

  if (inspection === undefined && !failed) return <Loading />
  const component = inspection?.version.zones.flatMap(({ components }) => components).find(({ id }) => id === componentId)
  const answer = inspection?.answers.get(componentId ?? '')
  const scan = inspection?.scans.find(({ id }) => id === scanId)
  const owner: PhotoOwner | undefined = scan ? { scanId: scan.id } : answer && { answerId: answer.id }

  const take = (of: PhotoOwner) =>
    run(async () => {
      const picture = await camera.current!.takePictureAsync({ exif: false })
      const photo = await savePhoto(newId(), picture.uri)
      try {
        await fleet.write((database) => addPhoto(database, photo, of))
      } catch (error) {
        deletePhotoFile(photo.id)
        throw error
      }
      if (isOpen()) router.back()
    })

  return (
    <Screen>
      {owner === undefined ? (
        <Paragraph>{text('walkaround.gone')}</Paragraph>
      ) : (
        <>
          <Paragraph>{scan ? text('photo.scan') : text('photo.defect', { component: component?.name ?? '' })}</Paragraph>
          {broken ? (
            <Problem>{text('camera.failed')}</Problem>
          ) : (
            <CameraAccess why={text('photo.need_camera')}>
              <CameraView
                ref={camera}
                style={styles.camera}
                onCameraReady={() => setReady(true)}
                onMountError={() => setBroken(true)}
              />
            </CameraAccess>
          )}
          {problem !== null && <Problem>{problem}</Problem>}
          {ready && !broken && <Button label={text('photo.take')} busy={busy} onPress={() => void take(owner)} />}
        </>
      )}
      <Button label={text('photo.without')} onPress={() => router.back()} disabled={busy} secondary />
    </Screen>
  )
}

const styles = StyleSheet.create({ camera: { flex: 1 } })
