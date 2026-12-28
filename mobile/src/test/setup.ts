// SPDX-License-Identifier: Apache-2.0

// The phone's own code does not run in Jest. Values in the secure store last for one test,
// so rendering the app again within a test acts like a restart.
const mockValues = new Map<string, string>()

jest.mock('expo-secure-store', () => ({
  AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY: 1,
  getItemAsync: jest.fn(async (key: string) => mockValues.get(key) ?? null),
  setItemAsync: jest.fn(async (key: string, value: string) => void mockValues.set(key, value)),
  deleteItemAsync: jest.fn(async (key: string) => void mockValues.delete(key)),
}))

jest.mock('../../modules/server-check', () => ({ failureOf: jest.fn(async () => 'unreachable') }))

const realFetch = globalThis.fetch
afterEach(() => {
  mockValues.clear()
  globalThis.fetch = realFetch
  jest.restoreAllMocks()
})
