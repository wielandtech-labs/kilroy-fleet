// SPDX-License-Identifier: Apache-2.0
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { ImageManipulator } from 'expo-image-manipulator'
import { Session } from '../session/session'
import { FakeServer, json, kilroyUrl, refuse } from '../test/server'
import { removeMetadata } from './metadata'
import { photoFile, photoFolder, savePhoto, sendPhoto } from './photos'

const mockFiles = new Map<string, Uint8Array>()
let mockFull = false

jest.mock('expo-file-system', () => {
  class Directory {
    uri: string
    constructor(...parts: (string | { uri: string })[]) {
      this.uri = parts.map((part) => (typeof part === 'string' ? part : part.uri)).join('/')
    }
    create() {}
  }
  class File extends Directory {
    type = 'image/jpeg'
    get exists() {
      return mockFiles.has(this.uri)
    }
    create() {
      mockFiles.set(this.uri, new Uint8Array())
    }
    async bytes() {
      return mockFiles.get(this.uri)!
    }
    get size() {
      return mockFiles.get(this.uri)?.length ?? 0
    }
    async digest() {
      return mockSha256(mockFiles.get(this.uri)!)
    }
    async write(content: Uint8Array) {
      mockFiles.set(this.uri, mockFull ? new Uint8Array() : content)
    }
    delete() {
      if (!mockFiles.delete(this.uri)) throw new Error('There is no such file')
    }
  }
  return { Directory, File, Paths: { document: 'file:///documents' } }
})

// Jest has no picture library. This one leaves the picture as it is, with all its metadata.
jest.mock('expo-image-manipulator', () => ({
  SaveFormat: { JPEG: 'jpeg' },
  ImageManipulator: {
    manipulate: jest.fn((uri: string) => ({
      renderAsync: async () => ({
        saveAsync: async () => {
          mockFiles.set(resizedUri, mockFiles.get(uri)!)
          return { uri: resizedUri, width: 160, height: 120 }
        },
      }),
    })),
  },
}))

const resizedUri = 'file:///cache/resized.jpg'
const cameraUri = 'file:///cache/camera.jpg'
const id = '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3'

/** Its Exif and XMP data, its comment and the bytes after its end all hold a place in Chicago. */
const withLocation = new Uint8Array(readFileSync('src/photos/testdata/gps.jpg'))

/** GPSInfo is the Exif entry 0x8825, of type 4. */
const traces = ['Exif', '\x88\x25\x00\x04', 'GPSLatitude', '41.8781', 'Example Phones', 'ftypmp42']

const mockSha256 = (bytes: Uint8Array) => createHash('sha256').update(bytes).digest('hex')
const latin1 = (bytes: Uint8Array) => Buffer.from(bytes).toString('latin1')

beforeEach(() => {
  mockFiles.clear()
  mockFiles.set(cameraUri, withLocation)
  mockFull = false
})

test('removes the location and keeps the picture', () => {
  const before = latin1(withLocation)
  const after = latin1(removeMetadata(withLocation))
  for (const trace of traces) {
    expect(before).toContain(trace)
    expect(after).not.toContain(trace)
  }
  expect(after).toContain('ICC_PROFILE')
  // The tables and the picture data are the rest of the file, up to its end.
  const picture = before.slice(before.indexOf('\xff\xdb'), before.lastIndexOf('\xff\xd9') + 2)
  expect(after.endsWith(picture)).toBe(true)
  expect(after.startsWith('\xff\xd8\xff')).toBe(true)
  expect(latin1(removeMetadata(removeMetadata(withLocation)))).toBe(after)
})

test('accepts padding before a marker', () => {
  const photo = latin1(withLocation)
  const end = photo.lastIndexOf('\xff\xd9')
  const padded = `${photo.slice(0, 2)}\xff\xff${photo.slice(2, end)}\xff${photo.slice(end)}`
  const cleaned = latin1(removeMetadata(Buffer.from(padded, 'latin1')))
  expect(cleaned.replace(/\xff+\xd9$/, '\xff\xd9')).toBe(latin1(removeMetadata(withLocation)))
})

test('refuses what is not a complete JPEG', () => {
  const end = latin1(withLocation).lastIndexOf('\xff\xd9')
  for (const length of [0, 1, 2, 3, 5, 100, end / 2, end, end + 1]) {
    expect(() => removeMetadata(withLocation.slice(0, length))).toThrow('not a complete JPEG')
  }
  expect(() => removeMetadata(Buffer.from('\x89PNG\r\n\x1a\n', 'latin1'))).toThrow('not a complete JPEG')
})

test('saves a small photo without the location, and deletes the original', async () => {
  const saved = await savePhoto(id, cameraUri)
  // Not in another folder: this one is kept out of iPhone backups.
  expect([...mockFiles.keys()]).toEqual([`${photoFolder().uri}/${id}.jpg`])
  const bytes = await photoFile(id).bytes()
  expect(latin1(bytes)).toBe(latin1(removeMetadata(withLocation)))
  expect(saved).toEqual({ id, sha256: mockSha256(bytes) })
  expect(ImageManipulator.manipulate).toHaveBeenCalledWith(cameraUri, { maxWidth: 2048, maxHeight: 2048 })
})

test('keeps the original if the phone is full', async () => {
  mockFull = true
  await expect(savePhoto(id, cameraUri)).rejects.toThrow('could not be saved')
  expect(mockFiles.has(cameraUri)).toBe(true)
  mockFull = false
  await expect(savePhoto(id, cameraUri)).resolves.toMatchObject({ id })
})

test('sends the saved photo with its hash, also after new tokens', async () => {
  const server = new FakeServer()
  const session = new Session()
  await session.load()
  await session.find(kilroyUrl)
  await session.confirmServer()
  await session.signIn('dana@example.com', 'correct horse')
  const saved = await savePhoto(id, cameraUri)

  const route = `PUT /api/v1/photos/${id}`
  server.routes[route] = (_, token) => (token === 'access-2' ? json(204, null) : refuse(401, 'unauthenticated'))
  const fetch = jest.spyOn(globalThis, 'fetch')
  await sendPhoto(session, saved, session.getState().account!.user.id)
  expect(server.count(route)).toBe(2)

  const [url, options = {}] = fetch.mock.calls.at(-1)!
  expect(url).toBe(`${kilroyUrl}/api/v1/photos/${id}?sha256=${saved.sha256}`)
  expect(new Headers(options.headers).get('Content-Type')).toBe('image/jpeg')
  expect(mockSha256(await (options.body as unknown as ReturnType<typeof photoFile>).bytes())).toBe(saved.sha256)
  expect(mockFiles.has(photoFile(id).uri)).toBe(true)
})
