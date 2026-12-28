// SPDX-License-Identifier: Apache-2.0
import type { SyncReference } from '../../api/client.gen'
import { Session } from '../session/session'
import { changes, FakeServer, json, kilroyUrl, refuse, vehicle, wholeFleet } from '../test/server'
import { FleetDatabase } from './database'
import { Fleet } from './fleet'

const syncRoute = 'GET /api/v1/sync/reference'
const settle = () => new Promise((resolve) => setTimeout(resolve, 20))

async function open() {
  const session = new Session()
  const fleet = new Fleet(session)
  const stop = fleet.start()
  await session.load()
  return { session, fleet, stop }
}

async function signedIn() {
  const server = new FakeServer()
  const app = await open()
  await app.session.find(kilroyUrl)
  await app.session.confirmServer()
  await app.session.signIn('dana@example.com', 'correct horse')
  await settle()
  return { server, ...app }
}

test('signing in downloads the fleet, and later syncs ask only for changes', async () => {
  const { server, fleet } = await signedIn()
  expect(fleet.getState()).toMatchObject({ loaded: true, vehicles: 2, syncing: false, failed: false })
  const cursors: (string | null)[] = []
  server.routes[syncRoute] = (_body, _token, query) => {
    cursors.push(query.get('cursor'))
    return json(200, cursors.length === 1 ? changes('2', { more: true, vehicles: [vehicle(3)] }) : changes('3'))
  }
  await fleet.sync()
  await fleet.sync()
  expect(cursors).toEqual(['1', '2', '3'])
  expect(fleet.getState().vehicles).toBe(3)
})

test('a sync that is interrupted leaves the earlier data, and the next one starts at the same place', async () => {
  const { server, fleet } = await signedIn()
  const { syncedAt } = fleet.getState()
  const answer = (_body: unknown, _token: unknown, query: URLSearchParams) => {
    if (query.get('cursor') === '2') server.online = false
    if (!server.online) throw new TypeError('fetch failed')
    return json(200, changes('2', { more: true, vehicles: [vehicle(3)], removed_ids: ['vehicle-1'] }))
  }
  server.routes[syncRoute] = answer
  await fleet.sync()
  expect(fleet.getState()).toMatchObject({ vehicles: 2, syncedAt, syncing: false, failed: true })
  expect(await (await FleetDatabase.open(kilroyUrl)).cursor()).toBe('1')

  server.online = true
  server.routes[syncRoute] = (_body, _token, query) =>
    json(200, query.get('cursor') === '1' ? changes('4', { vehicles: [vehicle(3)] }) : changes('4'))
  await fleet.sync()
  expect(fleet.getState()).toMatchObject({ vehicles: 3, failed: false })
})

test('the fleet is there after a restart without a connection, and syncs once there is one', async () => {
  const { server, stop } = await signedIn()
  stop()
  server.online = false
  const { session, fleet } = await open()
  await session.check()
  await settle()
  expect(fleet.getState()).toMatchObject({ loaded: true, vehicles: 2, failed: false })
  const before = server.count(syncRoute)
  server.online = true
  await session.check()
  await settle()
  expect(server.count(syncRoute)).toBe(before + 1)
  await session.check()
  await settle()
  expect(server.count(syncRoute)).toBe(before + 1)
})

test('two syncs at once share one download', async () => {
  const { server, fleet } = await signedIn()
  const before = server.count(syncRoute)
  await Promise.all([fleet.sync(), fleet.sync()])
  expect(server.count(syncRoute)).toBe(before + 1)
})

test('leaving the server forgets its fleet, even if an answer is still on its way', async () => {
  const { server, session, fleet } = await signedIn()
  let answer = () => {}
  server.routes[syncRoute] = async () => {
    await new Promise<void>((resolve) => (answer = resolve))
    return json(200, wholeFleet)
  }
  const syncing = fleet.sync()
  await settle()
  await session.forgetServer()
  answer()
  await syncing
  await settle()
  expect(fleet.getState()).toMatchObject({ loaded: false, vehicles: 0, syncedAt: null, syncing: false, failed: false })
  expect(await (await FleetDatabase.open(kilroyUrl)).summary()).toEqual({ vehicles: 0, syncedAt: null })
})

test('an old answer does not count after leaving the server and coming back', async () => {
  const { server, session, fleet } = await signedIn()
  const answers: ((page: SyncReference) => void)[] = []
  server.routes[syncRoute] = async () => json(200, await new Promise((resolve) => answers.push(resolve)))
  const old = fleet.sync()
  await settle()
  await session.forgetServer()
  await session.find(kilroyUrl)
  await session.confirmServer()
  await session.signIn('dana@example.com', 'correct horse')
  await settle()
  answers[0](changes('2', { vehicles: [vehicle(3)] }))
  await old
  await settle()
  expect(await (await FleetDatabase.open(kilroyUrl)).cursor()).toBeUndefined()
  answers[1](wholeFleet)
  await settle()
  expect(fleet.getState()).toMatchObject({ vehicles: 2, failed: false })
})

test('a sync that failed is tried again without the driver, less and less often', async () => {
  const { server, fleet, stop } = await signedIn()
  const answer = server.routes[syncRoute]
  server.routes[syncRoute] = () => refuse(500, 'internal')
  const timer = jest.spyOn(globalThis, 'setTimeout')
  // The timeout of a page is 60 seconds, the same as the second wait.
  const retries = () => timer.mock.calls.filter(([, delay]) => delay! >= 30_000 && delay !== 60_000)
  for (let failures = 0; failures < 8; failures++) await fleet.sync()
  expect(fleet.getState().failed).toBe(true)
  expect(retries().map(([, delay]) => delay! / 60_000)).toEqual([0.5, 2, 4, 8, 16, 16, 16])
  server.routes[syncRoute] = answer
  const [again] = retries()[0]
  ;(again as () => void)()
  await settle()
  expect(fleet.getState().failed).toBe(false)
  stop()
})

test('nothing is saved or tried again after the app stopped it', async () => {
  const { server, fleet, stop } = await signedIn()
  let fail = () => {}
  server.routes[syncRoute] = () => new Promise((_, reject) => (fail = () => reject(new TypeError('fetch failed'))))
  const syncing = fleet.sync()
  await settle()
  const timer = jest.spyOn(globalThis, 'setTimeout')
  stop()
  fail()
  await syncing
  expect(timer).not.toHaveBeenCalled()
})

test('another driver does not wait for a sync of the one before', async () => {
  const { server, session, fleet } = await signedIn()
  const answers: (() => void)[] = []
  server.routes[syncRoute] = async () => {
    await new Promise<void>((resolve) => answers.push(resolve))
    return json(200, changes('2', { vehicles: [vehicle(2 + answers.length)] }))
  }
  const first = fleet.sync()
  await settle()
  await session.signOut()
  const signIn = server.routes['POST /api/v1/app-session']
  server.routes['POST /api/v1/app-session'] = async (...request) => {
    const body = await (await signIn(...request)).json()
    return json(200, { ...body, user: { ...body.user, id: 'someone-else' } })
  }
  await session.signIn('sam@example.com', 'correct horse')
  await settle()
  expect(answers).toHaveLength(2)
  answers[1]()
  await settle()
  expect(fleet.getState()).toMatchObject({ vehicles: 3, syncing: false })
  answers[0]()
  await first
  expect(fleet.getState()).toMatchObject({ vehicles: 3, syncing: false, failed: false })
})

test('screens are told when the phone changes a report, and a sync drops only those it can contain', async () => {
  const { server, fleet } = await signedIn()
  const report = { vehicle_id: 'vehicle-1', component_id: 'component-1', zone_name: 'Front', component_name: 'Lights', severity: 'safety' as const, note: 'Out' }
  const { revision } = fleet.getState()
  await fleet.write((database) => database.saveReport({ ...report, id: 'early' }))
  await fleet.write((database) => database.saveReport({ ...report, id: 'late' }))
  await fleet.write((database) => database.markSent(['early']))
  expect(fleet.getState().revision).toBe(revision + 3)

  let answer = () => {}
  server.routes[syncRoute] = async () => {
    await new Promise<void>((resolve) => (answer = resolve))
    return json(200, changes('2'))
  }
  const syncing = fleet.sync()
  await settle()
  await fleet.write((database) => database.markSent(['late']))
  answer()
  await syncing
  const reports = async () => (await fleet.read((database) => database.vehicle('vehicle-1')))!.reports.map(({ id }) => id)
  expect(await reports()).toEqual(['late'])
  server.routes[syncRoute] = () => json(200, changes('3'))
  await fleet.sync()
  expect(await reports()).toEqual([])
})
