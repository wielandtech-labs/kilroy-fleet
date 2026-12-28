// SPDX-License-Identifier: Apache-2.0
import { Alert } from 'react-native'
import type { FleetDatabase } from '../fleet/database'
import { useFleet, useFleetData } from '../fleet/context'
import { photoFile } from '../photos/photos'
import { useSession } from '../session/context'
import { text } from '../text'
import { deleteInspections, loadInspection, loadWalkaround } from './walkaround'

/** The ID of the signed-in driver. Every inspection on the phone belongs to one. */
export function useDriver(): string {
  return useSession().state.account?.user.id ?? ''
}

export function useWalkaround(id: string) {
  const user = useDriver()
  return useFleetData(`walkaround ${user} ${id}`, (database: FleetDatabase) => loadWalkaround(database, user, id))
}

export function useInspection(id: string) {
  const user = useDriver()
  return useFleetData(`inspection ${user} ${id}`, (database: FleetDatabase) => loadInspection(database, user, id))
}

/** Deletes the file of a photo that no record names any more. */
export function deletePhotoFile(id: string): void {
  const file = photoFile(id)
  if (file.exists) file.delete()
}

/** Gives a function that deletes inspections after the driver confirmed it, and then runs `done`. */
export function useDelete() {
  const user = useDriver()
  const { fleet } = useFleet()
  return (
    which: Parameters<typeof deleteInspections>[2],
    question: { title: string; message: string },
    onConfirm: (task: () => Promise<void>) => void,
  ) => {
    const task = async () => {
      let photos: string[] = []
      await fleet.write(async (database) => {
        photos = await deleteInspections(database, user, which)
      })
      for (const photo of photos) deletePhotoFile(photo)
    }
    Alert.alert(question.title, question.message, [
      { text: text('cancel'), style: 'cancel' },
      { text: text('walkaround.delete_yes'), style: 'destructive', onPress: () => onConfirm(task) },
    ])
  }
}
