// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { User } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'
import { deviceName } from './Devices.tsx'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const sam: User = { id: 'sam', name: 'Sam Ortiz', email: 'sam@example.com', roles: ['driver'], permissions: [], active: true }
const phone = { id: 'phone', kind: 'app', name: "Sam's Pixel 9", signed_in_at: '2026-12-01T08:00:00Z', last_seen_at: '2026-12-02T08:00:00Z', current: false }

function open(path: string, answers: Parameters<typeof fakeServer>[1] = {}, user = userWith('admin')) {
  const users = [user, sam]
  let devices = [phone]
  const server = fakeServer(user, {
    'GET /api/v1/users': () => Response.json({ items: users, next_cursor: null }),
    'POST /api/v1/users': (_, init) => {
      users.push({ ...JSON.parse(init!.body as string), id: 'new', active: true })
      return Response.json(users.at(-1), { status: 201 })
    },
    'PATCH /api/v1/users/sam': (_, init) => {
      users[1] = { ...users[1], ...JSON.parse(init!.body as string) }
      return Response.json(users[1])
    },
    'GET /api/v1/devices': (url) => Response.json({ items: url.includes('user_id=sam') ? devices : [], next_cursor: null }),
    'DELETE /api/v1/devices/phone': () => {
      devices = []
      return new Response(null, { status: 204 })
    },
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return { server, users }
}

const dialog = () => within(screen.getByRole('dialog'))

test('a manager cannot open the user screens', async () => {
  const { server } = open('/users/sam', {}, userWith('manager'))
  await screen.findByRole('heading', { level: 1, name: 'You cannot open this page' })
  expect(screen.queryByRole('link', { name: 'Users' })).toBeNull()
  expect(server.fetch.mock.calls.some(([url]) => url.startsWith('/api/v1/users'))).toBe(false)
})

test('adding a user leads to their page', async () => {
  const { users } = open('/users')
  await userEvent.click(await screen.findByRole('button', { name: 'Add a user' }))
  await userEvent.type(dialog().getByLabelText('Name'), 'Kim Lee')
  await userEvent.type(dialog().getByLabelText('Email address'), 'kim')
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await dialog().findByText('Choose at least one.')
  expect(dialog().getByText('Enter an email address, such as dana@example.com.')).toBeDefined()

  await userEvent.type(dialog().getByLabelText('Email address'), '@example.com')
  await userEvent.click(dialog().getByLabelText('Mechanic'))
  await userEvent.click(dialog().getByLabelText('Can certify repairs'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await screen.findByRole('heading', { level: 1, name: 'Kim Lee' })
  expect(users.at(-1)).toMatchObject({ name: 'Kim Lee', email: 'kim@example.com', roles: ['mechanic'], permissions: ['certify_repairs'] })
})

test('users can be filtered by role and status', async () => {
  open('/users')
  await screen.findByRole('link', { name: 'Sam Ortiz' })
  await userEvent.selectOptions(screen.getByLabelText('Roles'), 'Admin')
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['Dana Reyes'])
  await userEvent.selectOptions(screen.getByLabelText('Account'), 'Deactivated')
  await screen.findByText('Nothing found')
})

test('editing changes roles and the certify permission', async () => {
  const { users } = open('/users/sam')
  await userEvent.click(await screen.findByRole('button', { name: 'Edit' }))
  expect(dialog().getByLabelText<HTMLInputElement>('Driver').checked).toBe(true)
  await userEvent.click(dialog().getByLabelText('Manager'))
  await userEvent.click(dialog().getByLabelText('Can certify repairs'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await screen.findByText('Sam Ortiz is saved.')
  expect([...users[1].roles].sort()).toEqual(['driver', 'manager'])
  expect(users[1].permissions).toEqual(['certify_repairs'])
  expect(screen.getByText('Manager, Driver')).toBeDefined()
})

test('a password link is shown once and can be copied', async () => {
  const url = 'https://kilroy.example.com/reset-password#token=SECRET'
  open('/users/sam', { 'POST /api/v1/users/sam/password-reset': () => Response.json({ url, expires_at: '2026-12-29T08:00:00Z' }, { status: 201 }) })
  const clicks = userEvent.setup() // which also stands in for the clipboard
  await clicks.click(await screen.findByRole('button', { name: 'Make a password link' }))
  expect((await screen.findByLabelText<HTMLInputElement>('Link')).value).toBe(url)
  await clicks.click(screen.getByRole('button', { name: 'Copy link' }))
  await screen.findByText('The link is copied.')
  expect(await navigator.clipboard.readText()).toBe(url)
  await clicks.click(dialog().getByRole('button', { name: 'Close' }))
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

test('a user can be deactivated and then has no password link', async () => {
  const { users } = open('/users/sam')
  await userEvent.click(await screen.findByRole('button', { name: 'Deactivate' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Deactivate' }))
  await screen.findByText('Sam Ortiz is deactivated.')
  expect(users[1].active).toBe(false)
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(screen.getByRole('button', { name: 'Reactivate' })).toBeDefined()
  expect(screen.queryByRole('button', { name: 'Make a password link' })).toBeNull()
})

test('the last admin is kept, with the reason', async () => {
  open('/users/sam', { 'PATCH /api/v1/users/sam': () => problem(409, 'last_admin') })
  await userEvent.click(await screen.findByRole('button', { name: 'Deactivate' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Deactivate' }))
  expect((await dialog().findByRole('alert')).textContent).toMatch(/^This is the only active admin/)
})

test('a device can be signed out', async () => {
  open('/users/sam')
  await userEvent.click(await screen.findByRole('button', { name: "Sign out Sam's Pixel 9" }))
  await userEvent.click(dialog().getByRole('button', { name: 'Sign out' }))
  await screen.findByText('The device is signed out.')
  await screen.findByText('Sam Ortiz is not signed in on any device.')
})

test('an unknown user is not found', async () => {
  open('/users/missing')
  await screen.findByRole('heading', { level: 1, name: 'Page not found' })
})

test.each([
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0', 'Edge on Windows'],
  ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Safari/605.1.15', 'Safari on Mac'],
  ['Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36', 'Chrome on Android'],
  ['curl/8.0', 'curl/8.0'],
  ['', 'Unknown device'],
])('names a browser that says %s', (name, expected) => {
  expect(deviceName({ kind: 'browser', name })).toBe(expected)
})
