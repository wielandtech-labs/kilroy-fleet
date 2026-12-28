// SPDX-License-Identifier: Apache-2.0

const marker = {
  start: 0xd8,
  end: 0xd9,
  scan: 0xda,
  app1: 0xe1,
  app2: 0xe2,
  app14: 0xee,
  app15: 0xef,
  comment: 0xfe,
}

const colorProfile = 'ICC_PROFILE'

function startsWith(bytes: Uint8Array, at: number, text: string): boolean {
  return [...text].every((letter, i) => bytes[at + i] === letter.charCodeAt(0))
}

/** The location, camera and time are in these, in several formats. Color information is not. */
function isMetadata(kind: number, photo: Uint8Array, at: number): boolean {
  if (kind === marker.comment) return true
  if (kind < marker.app1 || kind > marker.app15 || kind === marker.app14) return false
  return kind !== marker.app2 || !startsWith(photo, at + 4, colorProfile)
}

/** In picture data, 0xFF is followed by 0, or by a restart mark from 0xD0 to 0xD7. More 0xFF are padding. */
function endOfScan(photo: Uint8Array, from: number): number {
  let at = from
  while (at < photo.length) {
    const next = photo[at + 1]
    if (photo[at] === 0xff && next !== 0 && next !== 0xff && (next < 0xd0 || next > 0xd7)) break
    at++
  }
  return at
}

/**
 * Returns a JPEG without its metadata, and without anything after the end of the picture.
 * This also loses which side is up, so the picture itself must be upright.
 */
export function removeMetadata(photo: Uint8Array): Uint8Array<ArrayBuffer> {
  const notJpeg = () => new Error('This is not a complete JPEG')
  if (photo[0] !== 0xff || photo[1] !== marker.start) throw notJpeg()
  const kept = [photo.subarray(0, 2)]
  let at = 2
  for (;;) {
    if (photo[at] !== 0xff || at + 1 >= photo.length) throw notJpeg()
    if (photo[at + 1] === 0xff) {
      at++ // padding
      continue
    }
    const kind = photo[at + 1]
    if (kind === marker.end) break
    let next = at + 2 + ((photo[at + 2] << 8) | photo[at + 3])
    if (kind === marker.scan) next = endOfScan(photo, next)
    if (next > photo.length) throw notJpeg()
    if (!isMetadata(kind, photo, at)) kept.push(photo.subarray(at, next))
    at = next
  }
  kept.push(photo.subarray(at, at + 2))

  const result = new Uint8Array(kept.reduce((length, part) => length + part.length, 0))
  let end = 0
  for (const part of kept) {
    result.set(part, end)
    end += part.length
  }
  return result
}
