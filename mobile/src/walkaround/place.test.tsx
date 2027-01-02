// SPDX-License-Identifier: Apache-2.0
import { act, renderHook } from '@testing-library/react-native'
import { FleetDatabase } from '../fleet/database'
import { kilroyUrl } from '../test/server'
import { loadPlace, PlaceProvider, savePlace, useRestorePlace, useSavePlace } from './place'

const dana = 'dana'
const walkaround = { name: 'walkaround', params: { id: 'w1' } }
const zone = { name: 'zone', params: { inspection: 'i1', zone: 'front' } }
const home = { name: 'home' }

// Stands in for the router, so that a test decides when it reports which screens are open.
const mockRouter = { push: jest.fn() }
jest.mock('expo-router', () => ({ useRouter: () => mockRouter }))
let mockFleet: object
jest.mock('../fleet/context', () => ({ useFleet: () => ({ fleet: mockFleet }) }))
jest.mock('../session/context', () => ({ useSession: () => ({ state: { account: { user: { id: 'dana' } } } }) }))

let database: FleetDatabase
beforeEach(async () => {
  mockRouter.push.mockClear()
  database = await FleetDatabase.open(kilroyUrl)
  const run = (task: (database: FleetDatabase) => Promise<unknown>) => task(database)
  mockFleet = { read: run, write: run }
})

/** Opens the app. The result reports the open screens, as the router does, and gives what is saved then. */
async function openApp() {
  const { result } = await renderHook(
    () => {
      useRestorePlace()
      return useSavePlace()
    },
    { wrapper: PlaceProvider },
  )
  await act(async () => {})
  return async (...routes: { name: string; params?: object }[]) => {
    await act(async () => result.current({ routes }))
    return loadPlace(database, dana)
  }
}

test('the home screen does not replace the saved screens while they are being opened', async () => {
  await savePlace(database, dana, [walkaround, zone])
  const report = await openApp()
  expect(mockRouter.push).toHaveBeenCalledTimes(2)
  // A phone can stop the app after each of these.
  expect(await report(home)).toEqual([walkaround, zone])
  expect(await report(home, walkaround)).toEqual([walkaround, zone])
  expect(await report(home, walkaround, zone)).toEqual([walkaround, zone])
})

test('going back is saved once the screens are open', async () => {
  await savePlace(database, dana, [walkaround, zone])
  const report = await openApp()
  await report(home, walkaround, zone)
  expect(await report(home, walkaround)).toEqual([walkaround])
  expect(await report(home)).toEqual([])
})

test('another screen is saved even if the saved ones did not open', async () => {
  await savePlace(database, dana, [walkaround, zone])
  const report = await openApp()
  expect(await report(home, { name: 'pick' })).toEqual([{ name: 'pick' }])
  expect(await report(home)).toEqual([])
})
