// SPDX-License-Identifier: Apache-2.0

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
  Paths: { document: 'document' },
  File: jest.fn((_folder: string, name: string) => ({
    get exists() {
      return mockFiles.has(name)
    },
    // Like an iPhone, a full phone reports no error.
    create: () => void (mockFull || mockFiles.add(name)),
  })),
}))

/** Deletes the app's files but, like an iPhone, keeps the secure store. */
export function deleteApp() {
  mockFiles.clear()
}

/** While the phone is full, new files are not created. */
export function fillStorage(full: boolean) {
  mockFull = full
}

jest.mock('../../modules/server-check', () => ({ failureOf: jest.fn(async () => 'unreachable') }))

const realFetch = globalThis.fetch
afterEach(() => {
  mockValues.clear()
  mockFiles.clear()
  mockFull = false
  globalThis.fetch = realFetch
  jest.restoreAllMocks()
})
