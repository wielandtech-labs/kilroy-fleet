// SPDX-License-Identifier: Apache-2.0
import { fireEvent, render, screen } from '@testing-library/react-native'
import { Text } from 'react-native'
import { SafeAreaProvider } from 'react-native-safe-area-context'
import { CrashBoundary } from './components/CrashBoundary'
import { deleteCrash, saveCrash, savedCrashes, setCrashPlace } from './crashes'
import { Fleet } from './fleet/fleet'
import { Reporter } from './sending/reporter'
import { Session } from './session/session'
import { FakeServer, json, kilroyUrl, refuse, walkaroundFleet } from './test/server'
import { text } from './text'

const mockFiles = new Map<string, string>()
jest.mock('expo-file-system', () => {
  class Entry {
    uri: string
    constructor(...parts: (string | { uri: string })[]) {
      this.uri = parts.map((part) => (typeof part === 'string' ? part : part.uri)).join('/')
    }
  }
  class File extends Entry {
    get name() {
      return this.uri.split('/').at(-1)!
    }
    get exists() {
      return mockFiles.has(this.uri)
    }
    create() {
      mockFiles.set(this.uri, '')
    }
    writeSync(content: string) {
      mockFiles.set(this.uri, content)
    }
    textSync() {
      return mockFiles.get(this.uri)!
    }
    delete() {
      mockFiles.delete(this.uri)
    }
  }
  class Directory extends Entry {
    exists = true
    create() {}
    list() {
      return [...mockFiles.keys()].filter((uri) => uri.startsWith(`${this.uri}/`)).map((uri) => new File(uri))
    }
  }
  return { File, Directory, Paths: { document: 'document', cache: 'cache' } }
})

const route = 'PUT /api/v1/crash-reports/{id}'
let server: FakeServer
let stops: (() => void)[]
beforeEach(() => {
  mockFiles.clear()
  stops = []
  setCrashPlace({ server: null, screen: '/' })
  server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
  jest.useFakeTimers({ doNotFake: ['nextTick', 'setImmediate', 'queueMicrotask'] })
})
afterEach(async () => {
  for (const stop of stops) stop()
  jest.useRealTimers()
  await new Promise((done) => setTimeout(done, 20))
})

async function wait(ms: number) {
  jest.advanceTimersByTime(ms)
  for (let i = 0; i < 50; i++) await new Promise((done) => setImmediate(done))
}

/** The running app without its screens. */
async function open(): Promise<Session> {
  const session = new Session()
  const fleet = new Fleet(session)
  await session.load()
  stops.push(fleet.start(), new Reporter(session, fleet).start())
  await session.check()
  return session
}
async function signedIn(): Promise<Session> {
  const session = await open()
  await session.find(kilroyUrl)
  await session.confirmServer()
  await session.signIn('dana@example.com', 'correct horse')
  return session
}
function stopApp() {
  for (const stop of stops.splice(0)) stop()
}

test('a crash stays on the phone, and arrives once when the app is opened again', async () => {
  await signedIn()
  await wait(3000)
  setCrashPlace({ screen: '/walkaround/1' })
  const error = new TypeError('undefined is not a function')
  stopApp()
  saveCrash(error)
  // The same one again, such as from each time that a screen is drawn.
  saveCrash(error)
  expect(server.crashes.size).toBe(0)

  await open()
  await wait(3000)
  const [[id, report]] = [...server.crashes]
  expect(id).toMatch(/^[0-9a-f-]{36}$/)
  expect(report).toMatchObject({
    source: 'app',
    message: 'TypeError: undefined is not a function',
    stack: expect.stringContaining('crashes.test'),
    screen: '/walkaround/1',
    phone_id: server.phones[0].id,
  })
  expect(savedCrashes().size).toBe(0)
  stopApp()
  await open()
  await wait(3000)
  expect(server.requests.filter((request) => request.startsWith('PUT /api/v1/crash-reports/'))).toHaveLength(1)
})

test('a crash that the app survives is sent a moment later', async () => {
  await signedIn()
  await wait(3000)
  saveCrash(new Error('Survived'))
  await wait(3000)
  expect([...server.crashes.values()]).toMatchObject([{ message: 'Error: Survived' }])
})

test('a crash goes to no other server than the one the phone was connected to', async () => {
  setCrashPlace({ server: 'https://other.example.com' })
  saveCrash(new Error('Of the other server'))
  await signedIn()
  await wait(3000)
  expect(server.phones).toHaveLength(1)
  expect(server.crashes.size).toBe(0)
  expect(savedCrashes().size).toBe(0)
})

test('a crash waits while the server has no room for it, and is dropped when the server refuses it', async () => {
  const answer = server.routes[route]
  server.routes[route] = () => refuse(429, 'too_many_crash_reports')
  await signedIn()
  saveCrash(new Error('Waits'))
  await wait(3000)
  expect(savedCrashes().size).toBe(1)
  server.routes[route] = answer
  await wait(5 * 60_000)
  expect(server.crashes.size).toBe(1)
  expect(savedCrashes().size).toBe(0)

  server.routes[route] = () => refuse(400, 'bad_request')
  saveCrash(new Error('Is refused'))
  await wait(3000)
  expect(savedCrashes().size).toBe(0)
  expect(server.crashes.size).toBe(1)
})

test('the phone keeps no more than 20 crashes, and none that it cannot read', () => {
  for (let i = 0; i < 25; i++) saveCrash(new Error(`Number ${i}`))
  expect(savedCrashes().size).toBe(20)
  const [id] = savedCrashes().keys()
  mockFiles.set(`cache/crashes/${id}.json`, '{')
  expect(savedCrashes().size).toBe(19)
  expect(mockFiles.size).toBe(19)
  for (const id of savedCrashes().keys()) deleteCrash(id)
  expect(mockFiles.size).toBe(0)
})

test('a screen that fails leaves a page with a way to go on', async () => {
  jest.spyOn(console, 'error').mockImplementation(() => {})
  let broken = true
  const Broken = () => {
    if (broken) throw new Error('Cannot be drawn')
    return <Text>Zones</Text>
  }
  await render(
    <SafeAreaProvider initialMetrics={{ frame: { x: 0, y: 0, width: 360, height: 640 }, insets: { top: 0, left: 0, right: 0, bottom: 0 } }}>
      <CrashBoundary>
        <Broken />
      </CrashBoundary>
    </SafeAreaProvider>,
  )
  expect(screen.getByText(text('crash.title'))).toBeTruthy()
  expect([...savedCrashes().values()]).toMatchObject([{ report: { message: 'Error: Cannot be drawn' } }])
  broken = false
  await fireEvent.press(screen.getByRole('button', { name: 'Try again' }))
  expect(screen.getByText('Zones')).toBeTruthy()
})
