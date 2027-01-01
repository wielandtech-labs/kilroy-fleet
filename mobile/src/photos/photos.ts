// SPDX-License-Identifier: Apache-2.0
import { Directory, File, Paths } from 'expo-file-system'
import { ImageManipulator, SaveFormat } from 'expo-image-manipulator'
import { uploadPhoto } from '../../api/client.gen'
import type { Session } from '../session/session'
import { removeMetadata } from './metadata'

/** The server refuses larger photos. */
const maxSide = 2048
const quality = 0.8

/** A weak signal can take this long for one photo. */
const uploadTimeoutMs = 120_000

export interface SavedPhoto {
  /** A UUIDv7. Records name the photo by it. */
  id: string
  /** Of the saved file, as lower-case hex. */
  sha256: string
}

/** Where photos wait until they are sent. */
export const photoFolder = () => new Directory(Paths.document, 'photos')

/** Where a saved photo is. */
export function photoFile(id: string): File {
  return new File(photoFolder(), `${id}.jpg`)
}

/** Deletes the file of a photo that nothing on the phone needs any more. */
export function deletePhotoFile(id: string): void {
  const file = photoFile(id)
  if (file.exists) file.delete()
}

/**
 * Saves a picture from the camera under a new ID: upright, at most 2048 pixels long, and without
 * the location or other metadata. Then deletes the camera's own file, which can have a location.
 * If this fails, the camera's file is still there.
 */
export async function savePhoto(id: string, cameraUri: string): Promise<SavedPhoto> {
  const limits = { maxWidth: maxSide, maxHeight: maxSide }
  const picture = await ImageManipulator.manipulate(cameraUri, limits).renderAsync()
  const resized = new File((await picture.saveAsync({ format: SaveFormat.JPEG, compress: quality })).uri)
  let photo: Uint8Array<ArrayBuffer>
  try {
    photo = removeMetadata(await resized.bytes())
  } finally {
    resized.delete()
  }

  photoFolder().create({ intermediates: true, idempotent: true })
  const file = photoFile(id)
  await file.write(photo)
  // A full iPhone can fail to write without an error.
  if (file.size !== photo.length) throw new Error('The photo could not be saved')
  const sha256 = await file.digest('SHA-256')
  new File(cameraUri).delete()
  return { id, sha256 }
}

/** Sends a saved photo as the user who took it. It is safe to send the same photo again. */
export async function sendPhoto(session: Session, { id, sha256 }: SavedPhoto, as: string): Promise<void> {
  await session.authorized((options) => uploadPhoto(id, photoFile(id), { sha256 }, options), {
    timeout: uploadTimeoutMs,
    as,
  })
}
