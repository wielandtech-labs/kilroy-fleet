// SPDX-License-Identifier: Apache-2.0
import * as SecureStore from 'expo-secure-store'
import { getSession } from '../../api/client.gen'
import { PinServer } from '../test/pins'
import { json, kilroyUrl } from '../test/server'
import { deleteApp } from '../test/setup'
import { Session } from './session'

const pinRoute = 'POST /api/v1/app-session/pin'
const refreshRoute = 'POST /api/v1/app-session/refresh'
const day = 24 * 60 * 60_000

let server: PinServer
beforeEach(() => {
  server = new PinServer()
})

async function connected() {
  const session = new Session()
  await session.load()
  await session.find(kilroyUrl)
  await session.confirmServer()
  return session
}

/** A phone that an admin set up, and then left for the drivers. */
async function sharedPhone() {
  const session = await connected()
  await session.signIn('dana@example.com', 'correct horse')
  await session.setUpPins('Yard phone 3')
  await session.signOut()
  return session
}

async function restarted() {
  const session = new Session()
  await session.load()
  return session
}

const who = (session: Session) => session.getState().account?.user.id
const values = async () => {
  const names = new Set(jest.mocked(SecureStore.setItemAsync).mock.calls.map(([name]) => name))
  return (await Promise.all([...names].map((name) => SecureStore.getItemAsync(name)))).filter((value) => value !== null)
}
const later = (ms: number) => jest.spyOn(Date, 'now').mockReturnValue(Date.now() + ms)

test('a PIN does not work on a phone that is not set up, with or without a connection', async () => {
  const session = await connected()
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ code: 'phone_not_enrolled' })
  server.online = false
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ code: 'phone_not_enrolled' })
  expect(session.getState()).toMatchObject({ pinsWork: false, account: null })
  expect(server.count(pinRoute)).toBe(0)
})

test('a driver signs in with a code and PIN, and stays signed in after a restart', async () => {
  const session = await sharedPhone()
  await session.signInWithPin(' a1 ', '493817')
  expect(server.bodies.at(-1)).toEqual({ phone_secret: 'phone-secret', driver_code: 'A1', pin: '493817' })
  const again = await restarted()
  expect(who(again)).toBe('ana')
  expect(again.getState()).toMatchObject({ pinsWork: true, senders: ['ana'] })
})

test('the PIN itself is never stored', async () => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  expect((await values()).join()).not.toContain('493817')
})

test('a driver chooses their own PIN, which then also works without a connection', async () => {
  const session = await sharedPhone()
  server.drivers.A1.temporary = true
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ code: 'pin_change_needed' })
  await session.signInWithPin('A1', '493817', '771204')
  await session.signOut()
  server.online = false
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'wrong' })
  await session.signInWithPin('A1', '771204')
  expect(who(session)).toBe('ana')
})

describe('without a connection', () => {
  async function leftBy(...codes: string[]) {
    const session = await sharedPhone()
    for (const code of codes) {
      await session.signInWithPin(code, server.drivers[code].pin)
      await session.signOut()
    }
    server.online = false
    return session
  }

  test('only a driver who signed in on this phone before can sign in', async () => {
    const session = await leftBy('A1')
    await expect(session.signInWithPin('B2', '205964')).rejects.toMatchObject({ reason: 'needs_connection' })
    expect(session.getState().account).toBeNull()
    await session.signInWithPin('a1', '493817')
    expect(who(session)).toBe('ana')
    expect(who(await restarted())).toBe('ana')
  })

  test.each([
    ['the last day', 7 * day - 1000, true],
    ['later', 7 * day + 1000, false],
    ['a clock that was set back', -day, false],
  ])('it works for the days that the org set: %s', async (_, ms, works) => {
    const session = await leftBy('A1')
    later(ms)
    const signIn = session.signInWithPin('A1', '493817')
    if (works) await signIn
    else await expect(signIn).rejects.toMatchObject({ reason: 'needs_connection' })
    expect(who(session)).toBe(works ? 'ana' : undefined)
  })

  test('signing in without a connection does not make the days start again', async () => {
    const session = await leftBy('A1')
    later(6 * day)
    await session.signInWithPin('A1', '493817')
    await session.signOut()
    later(2 * day)
    await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'needs_connection' })
  })

  test('it never works if the org allows no days', async () => {
    server.offlineDays = 0
    const session = await leftBy('A1')
    await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'needs_connection' })
  })

  test('new days from the server count with the next tokens', async () => {
    const session = await leftBy('A1')
    server.online = true
    server.offlineDays = 0
    server.expire('ana')
    await session.authorized((options) => getSession(options), { as: 'ana' })
    server.online = false
    await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'needs_connection' })
  })

  test('five wrong tries need a connection, also if the app is closed in between', async () => {
    let session = await leftBy('A1')
    for (let i = 0; i < 5; i++) {
      await expect(session.signInWithPin('A1', '000000')).rejects.toMatchObject({ reason: 'wrong' })
      session = await restarted()
    }
    await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'needs_connection' })
    server.online = true
    await session.signInWithPin('A1', '493817')
    await session.signOut()
    server.online = false
    await session.signInWithPin('A1', '493817')
    expect(who(session)).toBe('ana')
  })

  test('a page from something in between counts as no connection', async () => {
    const session = await leftBy('A1')
    server.online = true
    server.routes[pinRoute] = () => new Response('<html>', { status: 403 })
    await session.signInWithPin('A1', '493817')
    expect(who(session)).toBe('ana')
  })
})

test.each([
  ['refused the PIN', 'invalid_credentials'],
  ['wants a work account', 'work_account_required'],
  ['has a new PIN for the driver', 'pin_change_needed'],
  ['does not know the phone any more', 'phone_not_enrolled'],
])('after the server %s, it does not work without a connection either', async (_, code) => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  await session.signOut()
  const answer = server.routes[pinRoute]
  server.routes[pinRoute] = () => json(403, { title: code, status: 403, code })
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ code })
  server.routes[pinRoute] = answer
  server.online = false
  await expect(session.signInWithPin('A1', '493817')).rejects.toThrow()
  expect(session.getState()).toMatchObject({ account: null, pinsWork: code !== 'phone_not_enrolled' })
})

test('a wrong PIN of someone else does not lock a driver out', async () => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  await session.signOut()
  await expect(session.signInWithPin('A1', '111222')).rejects.toMatchObject({ code: 'invalid_credentials' })
  server.online = false
  await session.signInWithPin('A1', '493817')
  expect(who(session)).toBe('ana')
})

test('drivers who share a phone keep their own sessions', async () => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  await session.signOut()
  await session.signInWithPin('B2', '205964')
  expect(session.getState()).toMatchObject({ account: { user: { id: 'ben' } }, senders: ['ben', 'ana'] })

  server.expire('ana')
  server.expire('ben')
  const as = (user?: string) => session.authorized((options) => getSession(options), { as: user })
  await expect(Promise.all([as('ana'), as('ana'), as()])).resolves.toMatchObject([
    { user: { id: 'ana' } },
    { user: { id: 'ana' } },
    { user: { id: 'ben' } },
  ])
  expect(server.count(refreshRoute)).toBe(2)
  const again = await restarted()
  expect(again.getState().senders).toEqual(['ben', 'ana'])
  await expect(again.authorized((options) => getSession(options), { as: 'ana' })).resolves.toMatchObject({ user: { id: 'ana' } })
})

test('a session that the server ended is forgotten without a word to the driver who uses the phone', async () => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  await session.signOut()
  await session.signInWithPin('B2', '205964')
  server.endSessions('ana')
  await expect(session.authorized((options) => getSession(options), { as: 'ana' })).rejects.toThrow('401')
  expect(session.getState()).toMatchObject({ account: { user: { id: 'ben' } }, senders: ['ben'] })
  expect((await restarted()).getState().senders).toEqual(['ben'])
  await session.signOut()
  server.online = false
  await expect(session.signInWithPin('A1', '493817')).rejects.toMatchObject({ reason: 'needs_connection' })
})

test.each([
  ['a new installation', async () => deleteApp()],
  ['another server', async (session: Session) => session.forgetServer()],
])('%s forgets the drivers and the setup', async (_, leave) => {
  const session = await sharedPhone()
  await session.signInWithPin('A1', '493817')
  await session.signOut()
  await session.signInWithPin('B2', '205964')
  await leave(session)
  expect((await restarted()).getState()).toMatchObject({ server: null, account: null, senders: [], pinsWork: false })
  expect(await values()).toEqual([])
})

describe('a work account', () => {
  const verifierOf = async () => (JSON.parse((await SecureStore.getItemAsync('pending'))!) as { verifier: string }).verifier

  test('signs in with the code from the browser and the secret of this app, once', async () => {
    const session = await connected()
    const address = new URL(await session.startWorkAccount())
    expect(address.origin + address.pathname).toBe(`${kilroyUrl}/api/v1/oidc/start`)
    expect(address.searchParams.get('app_challenge')).toMatch(/^[\w-]{43}$/)
    const verifier = await verifierOf()
    expect(address.href).not.toContain(verifier)
    let body = {}
    server.routes['POST /api/v1/app-session/work-account'] = (sent) => {
      body = sent
      return server.routes['POST /api/v1/app-session']({ password: 'correct horse' }, undefined, new URLSearchParams(), '')
    }
    // The phone closed the app while the browser was open.
    const again = await restarted()
    await again.finishWorkAccount({ code: 'once' })
    expect(body).toMatchObject({ code: 'once', verifier })
    expect(again.getState().account?.user.name).toBe('Dana Reyes')
    await again.finishWorkAccount({ code: 'once' })
    expect(server.count('POST /api/v1/app-session/work-account')).toBe(1)
  })

  test('that nobody asked for does nothing', async () => {
    const session = await connected()
    await session.finishWorkAccount({ code: 'forged' })
    expect(session.getState().account).toBeNull()
    expect(server.count('POST /api/v1/app-session/work-account')).toBe(0)
  })

  test('that failed says why', async () => {
    const session = await connected()
    await session.startWorkAccount()
    await expect(session.finishWorkAccount({ problem: 'no_account' })).rejects.toMatchObject({ problem: 'no_account' })
  })
})
