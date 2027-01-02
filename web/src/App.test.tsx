// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import App from './App.tsx'
import type { Role } from './api/client.gen.ts'
import { ApiError } from './api/errors.ts'
import type { Screen } from './screens.tsx'
import Page from './shell/Page.tsx'
import { fakeServer, problem, userWith } from './test/server.ts'

function Failing(): never {
  throw new Error('a bug')
}

const load = vi.fn(async () => 'fleet of ' + load.mock.calls.length)
function Fleet() {
  return <Page title="Fleet">{useQuery({ queryKey: ['fleet'], queryFn: load, staleTime: Infinity }).data}</Page>
}

function Expired() {
  useQuery({ queryKey: ['expired'], queryFn: async () => { throw new ApiError('unauthenticated', 401) } })
  return <Page title="Expired" />
}

const screens: Screen[] = [
  { path: '/', roles: ['manager', 'mechanic'], menu: 'Home', element: <Page title="Home" /> },
  { path: '/fleet', roles: ['manager'], menu: 'Fleet', element: <Fleet /> },
  { path: '/repairs', roles: ['mechanic'], menu: 'Repairs', element: <Page title="Repairs" /> },
  { path: '/users', roles: [], menu: 'Users', element: <Page title="Users" /> },
  { path: '/failing', roles: ['manager'], element: <Failing /> },
  { path: '/expired', roles: ['manager'], element: <Expired /> },
]

function open(path: string) {
  window.history.pushState(null, '', path)
  render(<App screens={screens} />)
}

const heading = (name: string) => screen.findByRole('heading', { level: 1, name })

async function signIn() {
  await userEvent.type(await screen.findByLabelText('Email address'), 'dana@example.com')
  await userEvent.type(screen.getByLabelText('Password'), 'a long password{Enter}')
}

test.each<{ roles: Role[]; menu: string[] }>([
  { roles: ['manager'], menu: ['Home', 'Fleet'] },
  { roles: ['mechanic'], menu: ['Home', 'Repairs'] },
  { roles: ['mechanic', 'manager'], menu: ['Home', 'Fleet', 'Repairs'] },
  { roles: ['admin'], menu: ['Home', 'Fleet', 'Repairs', 'Users'] },
])('$roles see only the menu for their roles', async ({ roles, menu }) => {
  fakeServer(userWith(...roles))
  open('/')
  const links = within(await screen.findByRole('navigation')).getAllByRole('link')
  expect(links.map((link) => link.textContent)).toEqual(menu)
})

test('a screen for another role stays closed', async () => {
  fakeServer(userWith('mechanic'))
  open('/fleet')
  await heading('You cannot open this page')
})

test('a driver is sent to the app, whatever the address', async () => {
  fakeServer(userWith('driver'))
  open('/fleet')
  await heading('Use the driver app')
  expect(screen.queryByRole('navigation')).toBeNull()
  expect(screen.getByRole('button', { name: 'Sign out' })).toBeDefined()
})

test('an unknown address says so', async () => {
  fakeServer(userWith('manager'))
  open('/missing')
  await heading('Page not found')
  expect(document.title).toBe('Page not found · Kilroy Fleet')
})

test('signing in shows the screen that was asked for, with the organization', async () => {
  const server = fakeServer(null)
  server.next = userWith('manager')
  open('/fleet')
  await signIn()
  await heading('Fleet')
  expect(window.location.pathname).toBe('/fleet')
  expect(within(screen.getByRole('banner')).getByText('Example Freight')).toBeDefined()
  expect(server.fetch).toHaveBeenCalledWith('/api/v1/session', expect.objectContaining({
    method: 'POST', body: JSON.stringify({ email: 'dana@example.com', password: 'a long password' }),
  }))
})

test('sign-in names empty fields and refusals', async () => {
  const server = fakeServer(null, { 'POST /api/v1/session': () => problem(403, 'invalid_credentials') })
  open('/')
  await userEvent.click(await screen.findByRole('button', { name: 'Sign in' }))
  const email = screen.getByLabelText('Email address')
  expect(email.getAttribute('aria-invalid')).toBe('true')
  expect(document.getElementById(email.getAttribute('aria-describedby')!)?.textContent).toBe('Fill in this field.')
  expect(document.activeElement).toBe(email)

  await signIn()
  expect((await screen.findByRole('alert')).textContent).toBe('The email address or password is wrong.')

  server.answers['POST /api/v1/session'] = () => problem(429, 'too_many_attempts', { 'Retry-After': '61' })
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  await screen.findByText('Too many attempts. Try again in 2 minutes.')
})

test('signing out goes home and forgets what was shown', async () => {
  load.mockClear()
  const server = fakeServer(userWith('manager'))
  server.next = userWith('admin')
  open('/fleet')
  await screen.findByText('fleet of 1')
  await userEvent.click(screen.getByRole('button', { name: 'Sign out' }))
  await heading('Sign in')
  expect(window.location.pathname).toBe('/')

  await signIn()
  await userEvent.click(await screen.findByRole('link', { name: 'Fleet' }))
  await screen.findByText('fleet of 2')
})

test('an ended session leads to sign-in', async () => {
  fakeServer(userWith('manager'))
  open('/expired')
  await heading('Sign in')
})

test('a server that does not answer can be tried again', async () => {
  const server = fakeServer(userWith('manager'))
  const answer = server.answers['GET /api/v1/session']
  server.answers['GET /api/v1/session'] = () => problem(400, 'bad_request')
  open('/')
  await heading('Something went wrong')
  server.answers['GET /api/v1/session'] = answer
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await heading('Home')
})

test('a failing screen keeps the header and menu, and is reported once', async () => {
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const server = fakeServer(userWith('manager'))
  open('/failing?q=Sam')
  await heading('Something went wrong')
  expect(screen.getByRole('navigation')).toBeDefined()

  const reports = () => server.fetch.mock.calls.filter(([url]) => url.startsWith('/api/v1/crash-reports/')).map(([, init]) => JSON.parse(init!.body as string))
  await vi.waitFor(() => expect(reports()).toHaveLength(1))
  expect(reports()[0]).toMatchObject({
    source: 'dashboard', version: '1.0.0', screen: '/failing', message: 'Error: a bug', stack: expect.stringContaining('App.test.tsx'),
  })
  // An error that leaves the screen as it is counts too, but the same one only once.
  const error = new TypeError('another bug')
  for (let i = 0; i < 2; i++) window.dispatchEvent(new ErrorEvent('error', { error }))
  window.dispatchEvent(new ErrorEvent('error', { message: 'ResizeObserver loop completed' }))
  await vi.waitFor(() => expect(reports()).toHaveLength(2))
  await new Promise((done) => setTimeout(done, 20))
  expect(reports().map(({ message }) => message)).toEqual(['Error: a bug', 'TypeError: another bug'])
  log.mockRestore()
})

test('changing screens moves the keyboard to the new one', async () => {
  fakeServer(userWith('manager'))
  open('/')
  await userEvent.click(await screen.findByRole('link', { name: 'Fleet' }))
  await heading('Fleet')
  expect(document.activeElement).toBe(screen.getByRole('main'))
})

test('a password link sets the password', async () => {
  const server = fakeServer(null, { 'POST /api/v1/password/reset': () => new Response(null, { status: 204 }) })
  open('/reset-password#token=SECRET')
  await heading('Choose a password')
  const password = screen.getByLabelText('New password')
  const repeat = screen.getByLabelText('Repeat the new password')

  await userEvent.type(password, '🚚🚚🚚🚚🚚🚚') // 12 for .length, 6 for the server
  await userEvent.type(repeat, 'other{Enter}')
  await screen.findByText('The two passwords do not match.')
  expect(password.getAttribute('aria-invalid')).toBe('true')

  await userEvent.clear(password)
  await userEvent.type(password, 'a long password')
  await userEvent.clear(repeat)
  await userEvent.type(repeat, 'a long password{Enter}')
  await screen.findByText('Your password is saved. Sign in with it now.')
  await heading('Sign in')
  const [, init] = server.fetch.mock.calls.find(([url]) => url === '/api/v1/password/reset')!
  expect(JSON.parse(init!.body as string)).toEqual({ token: 'SECRET', new_password: 'a long password' })
})

test('a password link that is used or cut off says so', async () => {
  fakeServer(null, { 'POST /api/v1/password/reset': () => problem(400, 'invalid_reset_link') })
  open('/reset-password#token=USED')
  await userEvent.type(await screen.findByLabelText('New password'), 'a long password')
  await userEvent.type(screen.getByLabelText('Repeat the new password'), 'a long password{Enter}')
  expect((await screen.findByRole('alert')).textContent).toMatch(/^This link no longer works/)
})

test('a password link without its token says so', async () => {
  fakeServer(null)
  open('/reset-password')
  await heading('This link is incomplete')
})
