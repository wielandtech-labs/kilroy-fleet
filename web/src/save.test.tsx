// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import App from './App.tsx'
import { fakeServer, userWith } from './test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const site = { id: 'north', name: 'North yard', time_zone: 'UTC', status: 'active' }
const type = { id: 'tractor', name: 'Tractor', inspection_types: ['pre_trip'], rule_set: 'none' }
const vehicle = {
  id: 't-1', unit_number: 'T-1', type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S-1',
  plate: null, meter_unit: 'mi', status: 'active', warnings: [],
}
const admin = userWith('admin')
const sam = { ...userWith('driver'), id: 'sam', name: 'Sam Ortiz', email: 'sam@example.com' }

/** Opens a page of a server that answers one request only when the returned function is called. */
function openWithSlow(request: string, answer: unknown, path: string) {
  const list = (...items: unknown[]) => () => Response.json({ items, next_cursor: null })
  let finish: () => void = () => {}
  const server = fakeServer(admin, {
    'GET /api/v1/sites': list(site),
    'GET /api/v1/vehicle-types': list(type),
    'GET /api/v1/vehicles': list(vehicle),
    'GET /api/v1/users': list(admin, sam),
    'GET /api/v1/devices': list(),
    [request]: () => new Promise((resolve) => { finish = () => resolve(Response.json(answer)) }),
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return { finish: () => finish(), wasSent: () => server.fetch.mock.calls.some(([url, init]) => `${init?.method} ${url}` === request) }
}

const dialog = () => within(screen.getByRole('dialog'))
const click = async (name: string) => userEvent.click(await screen.findByRole('button', { name }))

test.each([
  { path: '/sites', edit: 'Edit North yard', add: 'Add a site', field: 'Name', request: 'PATCH /api/v1/sites/north', answer: site, saved: 'North yard is saved.' },
  { path: '/vehicle-types', edit: 'Edit Tractor', add: 'Add a vehicle type', field: 'Name', request: 'PATCH /api/v1/vehicle-types/tractor', answer: type, saved: 'Tractor is saved.' },
  { path: '/vehicles', edit: 'Edit T-1', add: 'Add a vehicle', field: 'Unit number', request: 'PATCH /api/v1/vehicles/t-1', answer: vehicle, saved: 'T-1 is saved.' },
  { path: '/users/sam', edit: 'Edit', add: 'Edit', field: 'Name', request: 'PATCH /api/v1/users/sam', answer: sam, saved: 'Sam Ortiz is saved.' },
])('on $path, a slow save leaves a dialog that was opened later alone', async ({ path, edit, add, field, request, answer, saved }) => {
  const { finish, wasSent } = openWithSlow(request, answer, path)
  await click(edit)
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(wasSent()).toBe(true))
  await userEvent.click(dialog().getByRole('button', { name: 'Cancel' }))
  await click(add)
  await userEvent.clear(dialog().getByLabelText(field))
  await userEvent.type(dialog().getByLabelText(field), 'Typed since')

  finish()
  await screen.findByText(saved)
  expect(dialog().getByLabelText<HTMLInputElement>(field).value).toBe('Typed since')

  // The save of a dialog that is still open closes it.
  await userEvent.click(dialog().getByRole('button', { name: 'Cancel' }))
  await click(edit)
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => { finish(); expect(screen.queryByRole('dialog')).toBeNull() })
})

test('a user who is added slowly does not take the admin away from a dialog that was opened later', async () => {
  const { finish, wasSent } = openWithSlow('POST /api/v1/users', { ...sam, id: 'kim', name: 'Kim Lee' }, '/users')
  await click('Add a user')
  await userEvent.type(dialog().getByLabelText('Name'), 'Kim Lee')
  await userEvent.type(dialog().getByLabelText('Email address'), 'kim@example.com')
  await userEvent.click(dialog().getByLabelText('Driver'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(wasSent()).toBe(true))
  await userEvent.click(dialog().getByRole('button', { name: 'Cancel' }))
  await click('Add a user')
  await userEvent.type(dialog().getByLabelText('Name'), 'Typed since')

  finish()
  await screen.findByText(/^Kim Lee is added/)
  expect(dialog().getByLabelText<HTMLInputElement>('Name').value).toBe('Typed since')
  expect(window.location.pathname).toBe('/users')
})

test('an import that ends after its screen was left does not bring the user back', async () => {
  const { finish, wasSent } = openWithSlow('POST /api/v1/vehicles/import', { created: 1, updated: 0, unchanged: 0, warnings: [] }, '/vehicles/import')
  const file = new File(['unit_number\nT-2\n'], 'fleet.csv', { type: 'text/csv' })
  await userEvent.upload(await screen.findByLabelText('CSV file'), file)
  await vi.waitFor(() => { finish(); expect(screen.getByRole('button', { name: 'Import' })).toBeDefined() }) // ends the check
  await click('Import')
  await vi.waitFor(() => expect(wasSent()).toBe(true))
  await userEvent.click(screen.getByRole('link', { name: 'Sites' }))
  await screen.findByRole('heading', { level: 1, name: 'Sites' })

  finish()
  await screen.findByText('The import is saved. Added: 1. Updated: 0.')
  expect(window.location.pathname).toBe('/sites')
})
