// SPDX-License-Identifier: Apache-2.0
import { mkdtempSync, readdirSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { DatabaseSync } from 'node:sqlite'
import { FakeNfc, nfc } from './nfc'

// The phone's own code does not run in Jest. Values in the secure store last for one test,
// so rendering the app again within a test acts like a restart.
const mockValues = new Map<string, string>()
const mockFiles = new Set<string>()
let mockFull = false

jest.mock('expo-secure-store', () => ({
  AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY: 1,
  getItemAsync: jest.fn(async (key: string) => mockValues.get(key) ?? null),
  setItemAsync: jest.fn(async (key: string, value: string) => void mockValues.set(key, value)),
  deleteItemAsync: jest.fn(async (key: string) => void mockValues.delete(key)),
}))

jest.mock('expo-file-system', () => ({
  Paths: { document: 'file:///app/Documents' },
  Directory: jest.fn((folder: string, name: string) => ({ uri: `${folder}/${name}` })),
  File: jest.fn((_folder: string, name: string) => ({
    get exists() {
      return mockFiles.has(name)
    },
    // Like an iPhone, a full phone reports no error.
    create: () => void (mockFull || mockFiles.add(name)),
  })),
}))

jest.mock('expo-crypto', () => {
  const { createHash, randomBytes } = jest.requireActual<typeof import('node:crypto')>('node:crypto')
  return {
    CryptoDigestAlgorithm: { SHA256: 'SHA-256' },
    CryptoEncoding: { HEX: 'hex', BASE64: 'base64' },
    getRandomBytes: (count: number) => new Uint8Array(randomBytes(count)),
    digestStringAsync: async (_algorithm: string, data: string, { encoding = 'hex' }: { encoding?: 'hex' | 'base64' } = {}) =>
      createHash('sha256').update(data).digest(encoding),
  }
})

// A real SQLite, which Node has built in. Its files also last for one test.
const mockFolder = mkdtempSync(join(tmpdir(), 'kilroy-'))
const mockOpen = new Set<DatabaseSync>()

jest.mock('expo-sqlite', () => ({
  defaultDatabaseDirectory: '/app/Documents/SQLite',
  openDatabaseAsync: jest.fn(async (name: string) => {
    const { DatabaseSync: Database } = jest.requireActual<typeof import('node:sqlite')>('node:sqlite')
    const db = new Database(`${mockFolder}/${name}`)
    mockOpen.add(db)
    const connection = {
      execAsync: async (sql: string) => db.exec(sql),
      runAsync: async (sql: string, ...values: string[]) => db.prepare(sql).run(...values),
      getFirstAsync: async (sql: string, ...values: string[]) => db.prepare(sql).get(...values) ?? null,
      getAllAsync: async (sql: string, ...values: string[]) => db.prepare(sql).all(...values),
      withTransactionAsync: async (task: () => Promise<void>) => {
        db.exec('BEGIN')
        try {
          await task()
          db.exec('COMMIT')
        } catch (error) {
          db.exec('ROLLBACK')
          throw error
        }
      },
      closeAsync: async () => {
        db.close()
        mockOpen.delete(db)
      },
    }
    return connection
  }),
}))

jest.mock('expo-web-browser', () => ({ openAuthSessionAsync: jest.fn(async () => ({ type: 'cancel' })) }))

jest.mock('expo-audio', () => ({
  setAudioModeAsync: jest.fn(async () => {}),
  createAudioPlayer: jest.fn(() => ({ seekTo: jest.fn(async () => {}), play: jest.fn() })),
}))

nfc.install()

/** Deletes the app's files but, like an iPhone, keeps the secure store. */
export function deleteApp() {
  mockFiles.clear()
}

/** While the phone is full, new files are not created. */
export function fillStorage(full: boolean) {
  mockFull = full
}

jest.mock('../../modules/backup-exclusion', () => ({ excludeFolder: jest.fn() }))
jest.mock('../../modules/server-check', () => ({ failureOf: jest.fn(async () => 'unreachable') }))

const realFetch = globalThis.fetch
afterEach(() => {
  mockValues.clear()
  mockFiles.clear()
  mockFull = false
  Object.assign(nfc, new FakeNfc())
  for (const db of mockOpen) db.close()
  mockOpen.clear()
  for (const file of readdirSync(mockFolder)) rmSync(join(mockFolder, file))
  globalThis.fetch = realFetch
  jest.restoreAllMocks()
})

afterAll(() => rmSync(mockFolder, { recursive: true }))
