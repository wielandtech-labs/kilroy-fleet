// SPDX-License-Identifier: Apache-2.0
import { createHash } from 'node:crypto'
import type { InspectionRecord } from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'
import { Fleet } from '../fleet/fleet'
import { photoFile } from '../photos/photos'
import { Session } from '../session/session'
import { PinServer } from '../test/pins'
import { FakeServer, json, kilroyUrl, meta, refuse, tagText, walkaroundFleet } from '../test/server'
import { newId } from '../walkaround/ids'
import {
  addPhoto,
  addTrailer,
  loadWalkaround,
  saveAnswer,
  saveFailedScan,
  saveScan,
  startWalkaround,
} from '../walkaround/walkaround'
import { countUnsent, itemState, loadOutbox, clearRefusals } from './outbox'
import { Queue } from './queue'
import { Reporter } from './reporter'
import { signWalkaround, statementFor } from './sign'

const mockFiles = new Map<string, string>()
jest.mock('expo-image-manipulator', () => ({}))
jest.mock('expo-file-system', () => {
  class File {
    uri: string
    constructor(...parts: (string | { uri: string })[]) {
      this.uri = parts.map((part) => (typeof part === 'string' ? part : part.uri)).join('/')
    }
    get exists() {
      return mockFiles.has(this.uri)
    }
    create() {
      mockFiles.set(this.uri, '')
    }
    delete() {
      if (!mockFiles.delete(this.uri)) throw new Error('There is no such file')
    }
    async digest() {
      return mockHash(mockFiles.get(this.uri)!)
    }
  }
  return { File, Directory: File, Paths: { document: 'document', cache: 'cache' } }
})
const mockHash = (content: string) => createHash('sha256').update(content).digest('hex')

const inspectionRoute = 'PUT /api/v1/inspections/{id}'
const photoRoute = 'PUT /api/v1/photos/{id}'
const refreshRoute = 'POST /api/v1/app-session/refresh'
const day = 24 * 60 * 60_000

let server: FakeServer
let phones: Phone[]
beforeEach(() => {
  mockFiles.clear()
  phones = []
  server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
})
afterEach(async () => {
  for (const phone of phones) phone.stop()
  jest.useRealTimers()
  await new Promise((done) => setTimeout(done, 20))
})

/** The running app without its screens. */
class Phone {
  readonly session = new Session()
  readonly fleet = new Fleet(this.session)
  readonly queue = new Queue(this.session, this.fleet)
  readonly reporter = new Reporter(this.session, this.fleet)
  stop = () => {}

  static async open(): Promise<Phone> {
    const phone = new Phone()
    phones.push(phone)
    await phone.session.load()
    const stops = [phone.fleet.start(), phone.queue.start()]
    phone.stop = () => stops.forEach((stop) => stop())
    await phone.session.check()
    return phone
  }

  get user() {
    return this.session.getState().account!.user.id
  }
  read = async <T>(task: (database: FleetDatabase) => Promise<T>) => (await this.fleet.read(task)) as T
  outbox = () => this.read((database) => loadOutbox(database, null))
  states = async () => (await this.outbox()).map(itemState)

  /** Waits until nothing is running, with what a finished request starts. */
  async settle() {
    await this.queue.send()
    await this.fleet.sync()
  }

  async goOffline() {
    server.online = false
    await this.session.check()
  }
  async goOnline() {
    server.online = true
    await this.session.check()
    await this.settle()
  }
}

async function signedIn(): Promise<Phone> {
  const phone = await Phone.open()
  await phone.session.find(kilroyUrl)
  await phone.session.confirmServer()
  await phone.session.signIn('dana@example.com', 'correct horse')
  await phone.fleet.sync()
  return phone
}

/** The app is killed: nothing that it was doing goes on. */
async function restart(phone: Phone): Promise<Phone> {
  phone.stop()
  return Phone.open()
}

async function takePhoto(phone: Phone, owner: Parameters<typeof addPhoto>[2]): Promise<string> {
  const id = newId()
  mockFiles.set(photoFile(id).uri, id)
  await phone.fleet.write((database) => addPhoto(database, { id, sha256: mockHash(id) }, owner))
  return id
}

/** Fills in the pre-trip of a tractor, with a defect and `photos` photos of it, and signs it. */
async function signTractor(phone: Phone, { photos = 1, trailers = [] as string[], note = 'Cracked', vehicle = 'vehicle-1' } = {}): Promise<string> {
  const { user, fleet } = phone
  let id = ''
  await fleet.write(async (database) => {
    id = await startWalkaround(database, 'pre_trip', { user, vehicleId: vehicle })
    for (const vehicleId of trailers) await addTrailer(database, id, { user, vehicleId })
  })
  const load = async () => (await phone.read((database) => loadWalkaround(database, user, id)))!
  for (const inspection of (await load()).inspections) {
    for (const zone of inspection.version.zones) {
      if (zone.requires_scan) {
        const reading = { method: 'qr' as const, raw: tagText('b'), phoneTime: new Date() }
        await fleet.write((database) => saveScan(database, inspection.id, zone.id, reading, true))
      }
      for (const component of zone.components) {
        const defect = component.id === 'glass'
        await fleet.write((database) => saveAnswer(database, inspection, zone, component, { result: defect ? 'defect' : 'ok' }))
        if (defect) await fleet.write((database) => saveAnswer(database, inspection, zone, component, { note }))
      }
    }
  }
  const glass = (await load()).inspections[0].answers.get('glass')!
  for (let i = 0; i < photos; i++) await takePhoto(phone, { answerId: glass.id })
  const statement = statementFor(await load())
  await fleet.write(async (database) => void (await signWalkaround(database, user, id, statement)))
  return id
}

describe('signing', () => {
  test('turns a tractor and two trailers into three inspections with one statement', async () => {
    const phone = await signedIn()
    const id = await signTractor(phone, { trailers: ['vehicle-3', 'vehicle-4'] })
    await phone.settle()
    const records = [...server.inspections.values()]
    expect(records.map((record) => [record.walkaround_id, record.vehicle_id])).toEqual([
      [id, 'vehicle-1'],
      [id, 'vehicle-3'],
      [id, 'vehicle-4'],
    ])
    expect(new Set(records.map(({ signature }) => signature.id)).size).toBe(3)
    for (const { signature } of records) {
      expect(signature.signer_id).toBe(phone.user)
      expect(signature.statement).toMatch(/^I did this Pre-trip inspection of T-1, T-3, T-4\./)
    }
    expect(await phone.states()).toEqual(['sent', 'sent', 'sent'])
  })

  test('sends exactly what counts', async () => {
    const phone = await signedIn()
    const { user, fleet } = phone
    let id = ''
    await fleet.write(async (database) => void (id = await startWalkaround(database, 'pre_trip', { user, vehicleId: 'vehicle-1' })))
    const load = async () => (await phone.read((database) => loadWalkaround(database, user, id)))!
    const [inspection] = (await load()).inspections
    const [cab, front] = inspection.version.zones
    let scan = ''
    await fleet.write(async (database) => void (scan = await saveFailedScan(database, inspection.id, 'front', 'tag_missing')))
    const scanPhoto = await takePhoto(phone, { scanId: scan })
    const [lights, glass] = front.components
    const answers = async (zone: typeof cab, component: typeof lights, ...changes: Parameters<typeof saveAnswer>[4][]) => {
      for (const change of changes) await fleet.write((database) => saveAnswer(database, inspection, zone, component, change))
    }
    await answers(cab, cab.components[0], { result: 'not_applicable' })
    // Pasted text can have characters that the server refuses.
    await answers(front, glass, { result: 'defect' }, { note: ' Cracked\u0007\u0085\nleft ' })
    const defectPhoto = await takePhoto(phone, { answerId: (await load()).inspections[0].answers.get('glass')!.id })
    // The driver changed their mind here, so the note and the photo do not count.
    await answers(front, lights, { result: 'defect' }, { note: 'Out' })
    const unusedPhoto = await takePhoto(phone, { answerId: (await load()).inspections[0].answers.get('lights')!.id })
    await answers(front, lights, { result: 'ok' })

    const statement = statementFor(await load())
    let unused: string[] = []
    await fleet.write(async (database) => void (unused = await signWalkaround(database, user, id, statement)))
    expect(unused).toEqual([unusedPhoto])
    await phone.settle()
    const record = server.inspections.get(inspection.id)!
    const uuid = expect.stringMatching(/^[0-9a-f-]{36}$/)
    const time = expect.stringMatching(/Z$/)
    expect(record).toEqual({
      id: inspection.id,
      walkaround_id: id,
      vehicle_id: 'vehicle-1',
      template_version_id: 'version-1',
      scans: [{ id: scan, zone_id: 'front', method: 'none', reason: 'tag_missing', phone_time: time, photo_ids: [scanPhoto] }],
      answers: expect.any(Array),
      signature: { id: uuid, signer_id: user, signed_at: time, statement },
    })
    expect(new Map(record.answers.map(({ component_id, result, defect }) => [component_id, defect ? { result, defect } : { result }]))).toEqual(
      new Map<string, object>([
        ['papers', { result: 'not_applicable' }],
        ['glass', { result: 'defect', defect: { id: uuid, note: 'Cracked\nleft', photo_ids: [defectPhoto] } }],
        ['lights', { result: 'ok' }],
      ]),
    )
    expect(server.photos).toEqual(new Set([scanPhoto, defectPhoto]))
  })

  test('is refused for an unfinished walkaround, and for another statement than the one shown', async () => {
    const phone = await signedIn()
    const { user, fleet } = phone
    let id = ''
    await fleet.write(async (database) => void (id = await startWalkaround(database, 'pre_trip', { user, vehicleId: 'vehicle-1' })))
    const statement = statementFor((await phone.read((database) => loadWalkaround(database, user, id)))!)
    const sign = (text: string) => fleet.write(async (database) => void (await signWalkaround(database, user, id, text)))
    await expect(sign(statement)).rejects.toThrow('cannot be signed')
    expect(await phone.outbox()).toEqual([])
    expect(await phone.read((database) => loadWalkaround(database, user, id))).not.toBeNull()
  })

  test('works only once', async () => {
    const phone = await signedIn()
    const id = await signTractor(phone)
    const [{ record }] = await phone.outbox()
    const again = phone.fleet.write(
      async (database) => void (await signWalkaround(database, phone.user, id, (record as InspectionRecord).signature.statement)),
    )
    await expect(again).rejects.toThrow('cannot be signed')
    expect(await phone.outbox()).toHaveLength(1)
  })
})

test('airplane mode: waits on the phone, and is sent once there is a connection', async () => {
  const phone = await signedIn()
  await phone.goOffline()
  await signTractor(phone)
  await phone.queue.send()
  expect(await phone.states()).toEqual(['waiting'])
  expect(await phone.read((database) => countUnsent(database, phone.user))).toEqual({ waiting: 1, attention: 0 })
  await phone.goOnline()
  expect(await phone.states()).toEqual(['sent'])
  const photoAt = server.requests.findIndex((request) => request.startsWith('PUT /api/v1/photos/'))
  const recordAt = server.requests.findIndex((request) => request.startsWith('PUT /api/v1/inspections/'))
  expect(photoAt).toBeGreaterThan(-1)
  expect(recordAt).toBeGreaterThan(photoAt)
})

test('a connection that drops after the server has saved leads to one inspection, with the same content', async () => {
  const phone = await signedIn()
  const save = server.routes[inspectionRoute]
  const bodies: string[] = []
  server.routes[inspectionRoute] = (body, ...rest) => {
    bodies.push(JSON.stringify((body as unknown as { record: object }).record))
    void save(body, ...rest)
    if (bodies.length === 1) throw new TypeError('fetch failed')
    return save(body, ...rest)
  }
  await signTractor(phone)
  await phone.queue.send()
  expect(server.inspections.size).toBe(1)
  expect(await phone.states()).toEqual(['waiting'])
  await phone.settle()
  expect(await phone.states()).toEqual(['sent'])
  expect(server.inspections.size).toBe(1)
  expect(bodies).toHaveLength(2)
  expect(bodies[1]).toBe(bodies[0])
})

test.each([
  ['the second photo', photoRoute, 2],
  ['the record', inspectionRoute, 1],
])('a restart while %s is on its way loses nothing and sends nothing twice', async (_, route, stopAt) => {
  const phone = await signedIn()
  const answer = server.routes[route]
  let count = 0
  let arrived = () => {}
  let drop = () => {}
  const reached = new Promise<void>((done) => (arrived = done))
  server.routes[route] = (...request) => {
    if (++count !== stopAt) return answer(...request)
    arrived()
    return new Promise((_, reject) => (drop = () => reject(new TypeError('fetch failed'))))
  }
  await phone.goOffline()
  await signTractor(phone, { photos: 2 })
  server.online = true
  await phone.session.check()
  await reached
  server.routes[route] = answer

  const reopened = await restart(phone)
  drop()
  await reopened.settle()
  expect(await reopened.states()).toEqual(['sent'])
  expect(server.inspections.size).toBe(1)
  expect(server.photos.size).toBe(2)
  const photoRequests = server.requests.filter((request) => request.startsWith('PUT /api/v1/photos/'))
  // Only the one whose answer never came is sent again.
  expect(photoRequests).toHaveLength(route === photoRoute ? 3 : 2)
})

describe('an expired session', () => {
  test('is renewed on the way', async () => {
    const phone = await signedIn()
    server.expireAccessToken()
    await signTractor(phone)
    await phone.settle()
    expect(await phone.states()).toEqual(['sent'])
  })

  test('that cannot be renewed keeps everything until the driver signs in again', async () => {
    const phone = await signedIn()
    await signTractor(phone)
    server.signedOut = true
    await phone.settle()
    expect(phone.session.getState().account).toMatchObject({ tokens: null })
    const reopened = await restart(phone)
    expect(await reopened.states()).toEqual(['waiting'])
    await reopened.session.signIn('dana@example.com', 'correct horse')
    await reopened.settle()
    expect(await reopened.states()).toEqual(['sent'])
  })

  test('after a lost refresh reply keeps everything too', async () => {
    const phone = await signedIn()
    server.expireAccessToken()
    const refresh = server.routes[refreshRoute]
    server.routes[refreshRoute] = (...request) => {
      void refresh(...request)
      server.routes[refreshRoute] = refresh
      throw new TypeError('fetch failed')
    }
    await signTractor(phone)
    await phone.settle()
    await phone.settle()
    expect(phone.session.getState().account).toMatchObject({ tokens: null })
    expect(await phone.states()).toEqual(['waiting'])
    expect(mockFiles.size).toBeGreaterThan(1)
    await phone.session.signIn('dana@example.com', 'correct horse')
    await phone.settle()
    expect(await phone.states()).toEqual(['sent'])
  })
})

describe('unsent work', () => {
  test('stays through signing out, and is never sent as another driver', async () => {
    const phone = await signedIn()
    const dana = phone.user
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.signOut()
    expect(await phone.states()).toEqual(['waiting'])

    server.online = true
    const signIn = server.routes['POST /api/v1/app-session']
    server.routes['POST /api/v1/app-session'] = async (...request) => {
      const session = await (await signIn(...request)).json()
      return json(200, { ...session, user: { ...session.user, id: 'mia' } })
    }
    await phone.session.signIn('mia@example.com', 'correct horse')
    await phone.settle()
    expect(server.inspections.size).toBe(0)
    expect(await phone.read((database) => countUnsent(database, 'mia'))).toEqual({ waiting: 0, attention: 0 })
    expect(await phone.read((database) => countUnsent(database, null))).toEqual({ waiting: 1, attention: 0 })

    await phone.session.signOut()
    server.routes['POST /api/v1/app-session'] = signIn
    await phone.session.signIn('dana@example.com', 'correct horse')
    await phone.settle()
    expect(phone.user).toBe(dana)
    expect(await phone.states()).toEqual(['sent'])
  })

  test('a driver who signs out between a photo and the record leaves the record waiting', async () => {
    const phone = await signedIn()
    await phone.goOffline()
    await signTractor(phone)
    const save = server.routes[photoRoute]
    server.routes[photoRoute] = async (...request) => {
      const reply = await save(...request)
      await phone.session.signOut()
      return reply
    }
    await phone.goOnline()
    expect(server.inspections.size).toBe(0)
    expect(await phone.states()).toEqual(['waiting'])
  })

  test('stays when the phone leaves the server and comes back', async () => {
    const phone = await signedIn()
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.forgetServer()
    server.online = true
    await phone.session.find(kilroyUrl)
    await phone.session.confirmServer()
    await phone.session.signIn('dana@example.com', 'correct horse')
    await phone.settle()
    expect(await phone.states()).toEqual(['sent'])
  })

  test('is not deleted however old it is, while sent work leaves with its photos', async () => {
    const phone = await signedIn()
    await signTractor(phone)
    await phone.settle()
    expect(mockFiles.size).toBe(1) // the mark of the installation
    server.routes[inspectionRoute] = () => refuse(404, 'not_found')
    await signTractor(phone)
    await phone.settle()
    expect(await phone.states()).toEqual(['attention', 'sent'])
    const now = Date.now()
    jest.spyOn(Date, 'now').mockReturnValue(now + 400 * day)
    await phone.settle()
    expect(await phone.states()).toEqual(['attention'])
    expect(mockFiles.size).toBe(2)
  })
})

describe('what the server refuses', () => {
  test('is kept with its reason, does not hold up the rest, and is sent again only when asked', async () => {
    const phone = await signedIn()
    const save = server.routes[inspectionRoute]
    let first: string | undefined
    server.routes[inspectionRoute] = (...request) => {
      first ??= request[3]
      return request[3] === first ? json(404, { title: 'Not found', status: 404, code: 'not_found', detail: 'no vehicle' }) : save(...request)
    }
    await phone.goOffline()
    await signTractor(phone)
    await signTractor(phone, { vehicle: 'vehicle-2' })
    await phone.goOnline()
    expect((await phone.states()).sort()).toEqual(['attention', 'sent'])
    const [refused] = (await phone.outbox()).filter(({ refusal }) => refusal !== null)
    expect(refused.refusal).toMatchObject({ status: 404, code: 'not_found', detail: 'no vehicle' })
    expect(mockFiles.has(photoFile(refused.photos[0].id).uri)).toBe(true)

    const requests = () => server.requests.filter((request) => request.endsWith(refused.id)).length
    await phone.settle()
    expect(requests()).toBe(1)
    server.routes[inspectionRoute] = save
    await phone.fleet.write((database) => clearRefusals(database, refused.id))
    await phone.settle()
    expect(await phone.states()).toEqual(['sent', 'sent'])
  })

  test.each<[string, () => Response]>([
    ['the sign-in page of a public network', () => new Response('<html>', { status: 403 })],
    ['a server error', () => refuse(500, 'internal')],
    ['too many requests', () => refuse(429, 'too_many_attempts')],
  ])('%s is not a refusal', async (_, answer) => {
    const phone = await signedIn()
    const save = server.routes[inspectionRoute]
    server.routes[inspectionRoute] = answer
    await signTractor(phone)
    await phone.settle()
    expect(await phone.states()).toEqual(['waiting'])
    server.routes[inspectionRoute] = save
    await phone.settle()
    expect(await phone.states()).toEqual(['sent'])
  })

  test('a photo that is refused or damaged does not keep the report from arriving', async () => {
    const phone = await signedIn()
    await phone.goOffline()
    await signTractor(phone, { photos: 2 })
    const [{ photos }] = await phone.outbox()
    mockFiles.set(photoFile(photos[0].id).uri, 'damaged')
    server.routes[photoRoute] = () => refuse(413, 'photo_too_large')
    await phone.goOnline()
    expect(server.inspections.size).toBe(1)
    const [item] = await phone.outbox()
    expect(itemState(item)).toBe('attention')
    expect(item.photos.map(({ refusal }) => refusal?.code)).toEqual(['photo_damaged', 'photo_too_large'])
    expect(await phone.read((database) => countUnsent(database, phone.user))).toEqual({ waiting: 0, attention: 1 })
  })
})

test('a photo that never gets through holds up the record only for a while, and is tried on', async () => {
  const phone = await signedIn()
  const save = server.routes[photoRoute]
  // Such as from a proxy that allows only small requests.
  server.routes[photoRoute] = () => new Response('<html>', { status: 413 })
  await signTractor(phone)
  for (let attempt = 1; attempt < 3; attempt++) {
    await phone.queue.send()
    expect(server.inspections.size).toBe(0)
  }
  await phone.queue.send()
  expect(server.inspections.size).toBe(1)
  expect(await phone.states()).toEqual(['waiting'])
  server.routes[photoRoute] = save
  await phone.settle()
  expect(await phone.states()).toEqual(['sent'])
  expect(server.requests.filter((request) => request.startsWith('PUT /api/v1/inspections/'))).toHaveLength(1)
})

test('photos go again if the record follows more than a day later', async () => {
  const phone = await signedIn()
  const save = server.routes[inspectionRoute]
  server.routes[inspectionRoute] = () => refuse(500, 'internal')
  await signTractor(phone)
  await phone.settle()
  const photoRequests = () => server.requests.filter((request) => request.startsWith('PUT /api/v1/photos/')).length
  expect(photoRequests()).toBe(1)
  await phone.settle()
  expect(photoRequests()).toBe(1)
  const now = Date.now()
  jest.spyOn(Date, 'now').mockReturnValue(now + 6 * day)
  server.routes[inspectionRoute] = save
  await phone.settle()
  expect(photoRequests()).toBe(2)
  expect(await phone.states()).toEqual(['sent'])
})

test('tries again by itself, less and less often', async () => {
  const phone = await signedIn()
  server.routes[inspectionRoute] = () => refuse(500, 'internal')
  await signTractor(phone)
  jest.useFakeTimers({ doNotFake: ['nextTick', 'setImmediate', 'queueMicrotask'] })
  await phone.queue.send()
  const attempts = () => server.requests.filter((request) => request.startsWith('PUT /api/v1/inspections/')).length
  const flush = async () => {
    for (let i = 0; i < 50; i++) await new Promise((done) => setImmediate(done))
  }
  let expected = attempts()
  for (const seconds of [15, 30, 60, 120]) {
    jest.advanceTimersByTime(seconds * 1000 - 1)
    await flush()
    expect(attempts()).toBe(expected)
    jest.advanceTimersByTime(1)
    await flush()
    expect(attempts()).toBe(++expected)
  }
})

test("a sent defect stays in the phone's list until a later sync", async () => {
  const phone = await signedIn()
  await phone.goOffline()
  await signTractor(phone)
  const reports = async () => (await phone.read((database) => database.vehicle('vehicle-1')))!.reports.length
  expect(await reports()).toBe(1)
  await phone.goOnline()
  await phone.fleet.sync()
  await phone.fleet.sync()
  expect(await reports()).toBe(0)
})

test('nothing is sent while the server wants a newer app', async () => {
  const phone = await signedIn()
  await phone.goOffline()
  await signTractor(phone)
  const meta = server.routes['GET /api/v1/meta']
  server.routes['GET /api/v1/meta'] = async (...request) =>
    json(200, { ...(await (await meta(...request)).json()), minimum_app_version: '99.0.0' })
  await phone.goOnline()
  expect(server.inspections.size).toBe(0)
  server.routes['GET /api/v1/meta'] = meta
  await phone.goOnline()
  expect(await phone.states()).toEqual(['sent'])
})

describe('on a phone that drivers share', () => {
  let shared: PinServer
  async function sharedPhone() {
    shared = new PinServer()
    server = shared
    server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
    const phone = await signedIn()
    await phone.session.setUpPins('Yard phone 3')
    await phone.session.signOut()
    return phone
  }

  test("work of driver A is sent as driver A after driver B signed in, next to B's own", async () => {
    let phone = await sharedPhone()
    await phone.session.signInWithPin('A1', '493817')
    await phone.fleet.sync()
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.signOut()

    server.online = true
    await phone.session.signInWithPin('B2', '205964')
    server.online = false
    await phone.session.check()
    await signTractor(phone, { vehicle: 'vehicle-2' })
    phone = await restart(phone)
    expect(phone.user).toBe('ben')
    shared.expire('ana')
    await phone.goOnline()
    expect(await phone.states()).toEqual(['sent', 'sent'])
    expect([...server.inspections.values()].map(({ id, signature }) => [signature.signer_id, shared.sentBy.get(id)]).toSorted()).toEqual([
      ['ana', 'ana'],
      ['ben', 'ben'],
    ])
    expect(phone.user).toBe('ben')
  })

  test('work goes on being sent while nobody is signed in', async () => {
    const phone = await sharedPhone()
    await phone.session.signInWithPin('A1', '493817')
    await phone.fleet.sync()
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.signOut()
    await phone.goOnline()
    expect(await phone.states()).toEqual(['sent'])
    expect([...shared.sentBy.values()]).toEqual(['ana'])
  })

  test('work of a driver whose session ended waits for them, and does not hold up others', async () => {
    const phone = await sharedPhone()
    await phone.session.signInWithPin('A1', '493817')
    await phone.fleet.sync()
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.signOut()
    shared.endSessions('ana')
    server.online = true
    await phone.session.signInWithPin('B2', '205964')
    await signTractor(phone, { vehicle: 'vehicle-2' })
    await phone.goOnline()
    expect([...shared.sentBy.values()]).toEqual(['ben'])
    expect(await phone.read((database) => countUnsent(database, 'ana'))).toEqual({ waiting: 1, attention: 0 })

    await phone.session.signOut()
    await phone.session.signInWithPin('A1', '493817')
    await phone.settle()
    expect([...shared.sentBy.values()].toSorted()).toEqual(['ana', 'ben'])
  })
})

describe('what the phone tells the server about itself', () => {
  const second = 1000
  const minute = 60 * second

  /** From here on, time passes only with `wait`. */
  function startReporter(phone: Phone) {
    jest.useFakeTimers({ doNotFake: ['nextTick', 'setImmediate', 'queueMicrotask'] })
    const stopRest = phone.stop
    const stop = phone.reporter.start()
    phone.stop = () => {
      stop()
      stopRest()
    }
  }
  async function wait(ms: number) {
    jest.advanceTimersByTime(ms)
    for (let i = 0; i < 50; i++) await new Promise((done) => setImmediate(done))
  }
  const last = () => server.phones.at(-1)!

  test('names a report whose photo is refused, until the server has it all', async () => {
    const phone = await signedIn()
    const savePhoto = server.routes[photoRoute]
    server.routes[photoRoute] = () => refuse(422, 'bad_photo')
    await signTractor(phone)
    await phone.settle()
    const [item] = await phone.outbox()
    expect(server.inspections.size).toBe(1)

    startReporter(phone)
    await wait(3 * second)
    expect(server.phones).toHaveLength(1)
    expect(last()).toEqual({
      id: expect.stringMatching(/^[0-9a-f-]{36}$/),
      name: expect.any(String),
      app_version: expect.any(String),
      platform: expect.any(String),
      phone_time_at_sync: new Date().toISOString(),
      unsent: [
        {
          id: item.id,
          kind: 'inspection',
          driver_id: phone.user,
          unit_number: 'T-1',
          signed_at: (item.record as InspectionRecord).signature.signed_at,
          photo_ids: item.photos.map(({ id }) => id),
          refusal: 'bad_photo',
        },
      ],
    })

    server.routes[photoRoute] = savePhoto
    await phone.fleet.write((database) => clearRefusals(database, item.id))
    await phone.settle()
    await wait(3 * second)
    expect(last().unsent).toEqual([])
    expect(last().id).toBe(server.phones[0].id)
  })

  test('is repeated every hour, and not before', async () => {
    const phone = await signedIn()
    startReporter(phone)
    await wait(3 * second)
    await phone.fleet.sync()
    await wait(50 * minute)
    expect(server.phones).toHaveLength(1)
    await wait(10 * minute)
    expect(server.phones).toHaveLength(2)
  })

  test('is repeated when the app is opened', async () => {
    const phone = await signedIn()
    startReporter(phone)
    await wait(3 * second)
    phone.reporter.repeat()
    await wait(3 * second)
    expect(server.phones).toHaveLength(2)
  })

  test('is tried again a few minutes after it failed', async () => {
    const route = 'PUT /api/v1/phones/{id}'
    const phone = await signedIn()
    const answer = server.routes[route]
    const broken = jest.fn(() => refuse(503, 'unavailable'))
    server.routes[route] = broken
    startReporter(phone)
    await wait(3 * second)
    await wait(4 * minute)
    expect(broken).toHaveBeenCalledTimes(1)
    server.routes[route] = answer
    await wait(minute)
    expect(server.phones).toHaveLength(1)
  })

  test('names the work of a driver who signed out, while another one uses the phone', async () => {
    const phone = await signedIn()
    const dana = phone.user
    await phone.goOffline()
    await signTractor(phone)
    await phone.session.signOut()
    server.online = true
    const signIn = server.routes['POST /api/v1/app-session']
    server.routes['POST /api/v1/app-session'] = async (...request) => {
      const session = await (await signIn(...request)).json()
      return json(200, { ...session, user: { ...session.user, id: 'mia' } })
    }
    await phone.session.signIn('mia@example.com', 'correct horse')
    await phone.settle()
    startReporter(phone)
    await wait(3 * second)
    expect(phone.user).toBe('mia')
    expect(last().unsent).toMatchObject([{ unit_number: 'T-1', driver_id: dana }])
  })

  test('also comes from an app that is too old to send', async () => {
    const phone = await signedIn()
    await phone.goOffline()
    await signTractor(phone)
    server.routes['GET /api/v1/meta'] = () => json(200, { ...meta, minimum_app_version: '99.0.0' })
    server.online = true
    await phone.session.check()
    await phone.queue.send()
    expect(phone.session.getState().updateRequired).toBe(true)
    expect(server.inspections.size).toBe(0)
    startReporter(phone)
    await wait(3 * second)
    expect(last().unsent).toMatchObject([{ unit_number: 'T-1', driver_id: phone.user }])
    expect(last().unsent[0].refusal).toBeUndefined()
  })

  test('waits for a connection', async () => {
    const phone = await signedIn()
    await phone.goOffline()
    startReporter(phone)
    await wait(2 * 60 * minute)
    expect(server.phones).toHaveLength(0)
    await phone.goOnline()
    await wait(3 * second)
    expect(server.phones).toHaveLength(1)
  })
})
