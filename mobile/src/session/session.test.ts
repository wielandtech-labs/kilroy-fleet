// SPDX-License-Identifier: Apache-2.0
import * as SecureStore from 'expo-secure-store'
import { getSession } from '../../api/client.gen'
import { FakeServer, json, kilroyUrl, meta } from '../test/server'
import { deleteApp, fillStorage } from '../test/setup'
import { isAdmin, Session } from './session'

const refreshRoute = 'POST /api/v1/app-session/refresh'
const signOutRoute = 'DELETE /api/v1/session'

async function signedIn() {
  const server = new FakeServer()
  const session = new Session()
  await session.load()
  await session.find(kilroyUrl)
  await session.confirmServer()
  await session.signIn('dana@example.com', 'correct horse')
  return { server, session }
}

async function restarted() {
  const session = new Session()
  await session.load()
  return session
}

const settle = () => new Promise((resolve) => setImmediate(() => resolve(undefined)))
const whoAmI = (session: Session) => session.authorized((options) => getSession(options))

test('stays signed in after a restart', async () => {
  await signedIn()
  const session = await restarted()
  expect(session.getState().server?.organizationName).toBe('Example Freight')
  await expect(whoAmI(session)).resolves.toMatchObject({ user: { name: 'Dana Reyes' } })
})

test('keeps everything in the secure store, out of backups', async () => {
  await signedIn()
  for (const [, , options] of jest.mocked(SecureStore.setItemAsync).mock.calls) {
    expect(options).toEqual({ keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY })
  }
})

test('requests that find an expired token share one refresh', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  await Promise.all([whoAmI(session), whoAmI(session), whoAmI(session)])
  expect(server.count(refreshRoute)).toBe(1)
  await expect(whoAmI(await restarted())).resolves.toBeDefined()
  expect(server.count(refreshRoute)).toBe(1)
})

test('new tokens are stored before they are used', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  let stored = false
  jest.mocked(SecureStore.setItemAsync).mockImplementationOnce(async () => {
    await settle()
    expect(server.requests.at(-1)).toBe(refreshRoute)
    stored = true
  })
  await whoAmI(session)
  expect(stored).toBe(true)
})

test('a lost refresh answer signs the phone out but remembers the driver', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  const refresh = server.routes[refreshRoute]
  server.routes[refreshRoute] = (...request) => {
    void refresh(...request)
    server.routes[refreshRoute] = refresh
    throw new TypeError('fetch failed')
  }
  await expect(whoAmI(session)).rejects.toThrow('no usable answer')
  expect(session.getState().account?.tokens).not.toBeNull()

  await expect(whoAmI(session)).rejects.toThrow('401')
  for (const { account } of [session.getState(), (await restarted()).getState()]) {
    expect(account).toMatchObject({ user: { email: 'dana@example.com' }, tokens: null })
  }
})

test.each([
  ['a 401 page from something in between', () => new Response('<html>', { status: 401 })],
  ['a server error', () => json(503, { title: 'Down', status: 503, code: 'unavailable' })],
])('%s does not sign the phone out', async (_, answer) => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  server.routes[refreshRoute] = answer
  await expect(whoAmI(session)).rejects.toThrow()
  expect(session.getState().account?.tokens).not.toBeNull()
})

test('signing out ends the session on the server, even with an expired token', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  await session.signOut()
  expect(session.getState().account).toBeNull()
  await settle()
  expect(server.signedOut).toBe(true)
  expect(server.requests.at(-1)).toBe(signOutRoute)
})

test('signing out works without a connection', async () => {
  const { server, session } = await signedIn()
  server.online = false
  await session.signOut()
  expect((await restarted()).getState().account).toBeNull()
})

test('signing out during a refresh does not bring the session back', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  const request = whoAmI(session)
  await settle()
  await session.signOut()
  await request.catch(() => {})
  await settle()
  expect(session.getState().account).toBeNull()
  expect((await restarted()).getState().account).toBeNull()
  expect(server.signedOut).toBe(true)
})

test('tokens never go to a server that replaced the current one', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  const refresh = server.routes[refreshRoute]
  let answer = () => {}
  server.routes[refreshRoute] = async (...request) => {
    await new Promise<void>((resolve) => (answer = resolve))
    return refresh(...request)
  }
  await session.signOut()
  await settle()
  await session.forgetServer()
  await session.find('https://other.example.com')
  answer()
  await settle()
  expect(server.requests.filter((request) => request.includes('other.example.com'))).toEqual([
    'GET https://other.example.com/api/v1/meta',
  ])
  expect(server.count(signOutRoute)).toBe(1)
})

test('a new installation does not open as the previous driver', async () => {
  await signedIn()
  deleteApp()
  expect((await restarted()).getState()).toMatchObject({ server: null, account: null })
})

test('a new installation that cannot clear the old values does not use them', async () => {
  await signedIn()
  deleteApp()
  jest.mocked(SecureStore.deleteItemAsync).mockRejectedValueOnce(new Error('keychain busy'))
  const session = await restarted()
  expect(session.getState()).toMatchObject({ loaded: true, server: null, account: null })
  await session.find(kilroyUrl)
  await session.confirmServer()
  expect((await restarted()).getState()).toMatchObject({ server: { url: kilroyUrl }, account: null })
})

test('stays signed in although the phone was full at the first start', async () => {
  fillStorage(true)
  const session = await restarted()
  new FakeServer()
  await session.find(kilroyUrl)
  await session.confirmServer()
  fillStorage(false)
  await session.signIn('dana@example.com', 'correct horse')
  expect((await restarted()).getState().account?.user.name).toBe('Dana Reyes')
})

/** Holds back the server's next description until `answer` is called. */
function delayMeta(server: FakeServer) {
  const route = server.routes['GET /api/v1/meta']
  let answer: (response: Response) => void = () => {}
  server.routes['GET /api/v1/meta'] = () => {
    server.routes['GET /api/v1/meta'] = route
    return new Promise((resolve) => (answer = resolve))
  }
  return (response: Response) => answer(response)
}

test('an old check that ends late does not hide a newer one', async () => {
  const { server, session } = await signedIn()
  const answer = delayMeta(server)
  const slow = session.check()
  await session.check()
  answer(new Response('', { status: 502 }))
  await slow
  expect(session.getState().connection).toBe('connected')
})

test('finds out that an admin signed the phone out, even if another check starts meanwhile', async () => {
  const { server } = await signedIn()
  server.signedOut = true
  const session = await restarted()
  const answer = delayMeta(server)
  const resumed = session.resume()
  const newer = session.check()
  answer(json(200, meta))
  await Promise.all([resumed, newer])
  expect(session.getState().account?.tokens).toBeNull()
})

test('an old search that ends late does not replace the server to confirm', async () => {
  const server = new FakeServer()
  const session = new Session()
  await session.load()
  const answer = delayMeta(server)
  const slow = session.find('https://slow.example.com')
  await expect(session.find(kilroyUrl)).resolves.toBe('found')
  answer(json(200, { ...meta, organization_name: 'Slow Freight' }))
  await expect(slow).resolves.toBe('stopped')
  await session.confirmServer()
  expect(session.getState().server).toEqual({ url: kilroyUrl, organizationName: 'Example Freight', workAccounts: false })
  await session.signIn('dana@example.com', 'correct horse')
})

test('learns of new roles when the app opens, without a new sign-in', async () => {
  const { server, session } = await signedIn()
  expect(isAdmin(session.getState())).toBe(false)
  server.roles = ['driver', 'admin']
  await session.resume()
  expect(isAdmin(session.getState())).toBe(true)
  const again = await restarted()
  expect(isAdmin(again.getState())).toBe(true)
  await expect(whoAmI(again)).resolves.toBeDefined()
})

test('keeps new tokens when it learns of new roles at the same time', async () => {
  const { server, session } = await signedIn()
  server.expireAccessToken()
  server.roles = ['admin']
  await session.resume()
  expect(isAdmin(session.getState())).toBe(true)
  server.expireAccessToken()
  await expect(whoAmI(await restarted())).resolves.toBeDefined()
})
