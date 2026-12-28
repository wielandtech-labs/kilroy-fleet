// SPDX-License-Identifier: AGPL-3.0-or-later

// Sends photos as docs/CONTRACTS.md asks, "Photos": a JPEG of limited size, without metadata.
import { uploadPhoto } from './api/client.gen.ts'
import { ApiError, call } from './api/errors.ts'
import { newId } from './ids.ts'

const longestSide = 2048 // pixels, the most that the server takes

/** Uploads a picture that someone chose, and returns the ID for the record that will name it. */
export async function sendPhoto(file: File): Promise<string> {
  const photo = await toJpeg(file)
  const digest = await crypto.subtle.digest('SHA-256', await photo.arrayBuffer())
  const sha256 = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('')
  const id = newId()
  await call(uploadPhoto(id, photo, { sha256 }))
  return id
}

/** Draws the picture again, which leaves its metadata behind, such as the location. */
async function toJpeg(file: File): Promise<Blob> {
  let picture: ImageBitmap
  try {
    picture = await createImageBitmap(file)
  } catch {
    throw new ApiError('not_a_photo') // or a format that this browser cannot read
  }
  const scale = Math.min(1, longestSide / Math.max(picture.width, picture.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.round(picture.width * scale))
  canvas.height = Math.max(1, Math.round(picture.height * scale))
  const context = canvas.getContext('2d')!
  context.fillStyle = '#fff' // JPEG has no transparency
  context.fillRect(0, 0, canvas.width, canvas.height)
  context.drawImage(picture, 0, 0, canvas.width, canvas.height)
  picture.close()
  const photo = await new Promise<Blob | null>((resolve) => { canvas.toBlob(resolve, 'image/jpeg', 0.85) })
  if (!photo) throw new ApiError('not_a_photo')
  return photo
}
