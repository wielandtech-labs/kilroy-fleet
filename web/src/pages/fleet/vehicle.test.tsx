// SPDX-License-Identifier: AGPL-3.0-or-later
import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { Role, Vehicle, VehicleHold } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const hold: VehicleHold = {
  id: 'hold-1', reason: 'Insurance claim', placed_by: 'mia', placed_at: '2026-12-28T10:00:00Z', released_by: null, released_at: null, release_reason: null,
}
const vehicle: Vehicle = {
  id: 'truck', unit_number: 'T-1', type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S-1', plate: null, meter_unit: 'mi',
  status: 'active', vehicle_status: 'ok', hold: null, warnings: [],
}
const defect = (id: string, severity: string, note: string) => ({
  id, revision: 1, vehicle_id: 'truck', component_id: null, zone_name: null, component_name: null, status: 'open', severity, assignee_id: null,
  reported_at: '2026-12-28T09:00:00Z', reported_by: 'dana', inspection_id: null, note, photo_ids: [],
})
const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })

function open(role: Role, now: Partial<Vehicle>, answers: Parameters<typeof fakeServer>[1] = {}) {
  const server = fakeServer(userWith(role), {
    'GET /api/v1/sites': list([{ id: 'north', name: 'North yard', time_zone: 'UTC', status: 'active' }]),
    'GET /api/v1/vehicle-types': list([{ id: 'tractor', name: 'Tractor', inspection_types: ['pre_trip'], rule_set: 'none' }]),
    'GET /api/v1/people': list([{ id: 'mia', name: 'Mia Chen', roles: ['manager'], active: true }]),
    'GET /api/v1/vehicles/truck': () => Response.json({ ...vehicle, ...now }),
    'GET /api/v1/vehicles/truck/holds': list([]),
    'GET /api/v1/defects': list([]),
    'GET /api/v1/inspection-log': list([]),
    'GET /api/v1/exports': list([]),
    ...answers,
  })
  window.history.pushState(null, '', '/vehicles/truck')
  render(<App />)
  return server
}

test('shows every reason why a vehicle must not be operated', async () => {
  const server = open('mechanic', { vehicle_status: 'do_not_operate', hold }, {
    'GET /api/v1/defects': (url) => list(url.includes('resolved') ? [] : [defect('d-1', 'safety', 'Brake hose leaks'), defect('d-2', 'minor', 'Wiper squeaks')])(),
    'GET /api/v1/vehicles/truck/holds': list([hold]),
  })
  expect(await screen.findByText('A manager placed a hold: Insurance claim')).toBeDefined()
  expect(await screen.findByText('1 safety-critical defect has no signed certification yet.')).toBeDefined()
  expect(screen.getByText('Do not operate')).toBeDefined()
  expect(screen.getByRole('rowheader', { name: 'Wiper squeaks' })).toBeDefined()
  expect((await screen.findByText(/^Mia Chen, /)).closest('tr')!.textContent).toContain('Not released')
  const queries = server.fetch.mock.calls.map(([url]) => url).filter((url) => url.startsWith('/api/v1/defects'))
  expect(queries).toContain('/api/v1/defects?vehicle_id=truck&status=open&status=in_progress&status=waiting_parts&limit=200')
  expect(within(screen.getByRole('main')).queryAllByRole('button')).toEqual([]) // only managers change holds
})

test('shows the inspections to managers, and the repairs with who certified them', async () => {
  const signed = { id: 'c', revision: 1, kind: 'repaired', statement: 'I certify the repair.', statement_version: 1, signer_id: 'mia', signed_at: '2026-12-28T11:00:00Z', record_sha256: 'ab' }
  const answers = {
    'GET /api/v1/defects': (url: string) => list(url.includes('resolved') ? [{ ...defect('d-3', 'minor', 'Horn is silent'), status: 'resolved', last_certification: signed }] : [])(),
    'GET /api/v1/inspection-log': list([
      { id: 'i-1', vehicle_id: 'truck', site_id: 'north', inspection_type: 'pre_trip', at: '2026-12-28T09:00:00Z', time_zone: 'UTC', result: 'defects', driver_id: 'mia' },
      { id: 'e-1', vehicle_id: 'truck', site_id: 'north', inspection_type: 'pre_trip', at: '2026-12-27T09:00:00Z', time_zone: 'UTC', result: 'missed' },
    ]),
  }
  const server = open('manager', {}, answers)
  const repair = (await screen.findByRole('rowheader', { name: 'Horn is silent' })).closest('tr')!
  await vi.waitFor(() => expect(repair.textContent).toMatch(/Mia Chen, .*The defect is repaired/))
  const inspections = within(await screen.findByRole('region', { name: 'Inspection history' }))
  expect(inspections.getAllByRole('link').map((link) => link.getAttribute('href'))).toEqual(['/inspections/i-1'])
  expect(inspections.getByRole('rowheader', { name: /^Due / }).closest('tr')!.textContent).toContain('Missed')
  expect(screen.getByRole('link', { name: 'Show them with filters' }).getAttribute('href')).toBe('/inspections?vehicle=truck')
  const asked = server.fetch.mock.calls.map(([url]) => url)
  expect(asked).toContain('/api/v1/inspection-log?vehicle_id=truck')
  expect(asked).toContain('/api/v1/defects?vehicle_id=truck&status=resolved&status=closed&order=newest')
})

test('a mechanic sees the repairs but not the inspections', async () => {
  const server = open('mechanic', {})
  await screen.findByRole('heading', { name: 'Repair history' })
  await screen.findByText('No fixed defects yet')
  expect(screen.queryByRole('heading', { name: 'Inspection history' })).toBeNull()
  expect(screen.queryByRole('heading', { name: 'Exports' })).toBeNull()
  expect(server.fetch.mock.calls.some(([url]) => url.startsWith('/api/v1/inspection-log'))).toBe(false)
})

test('a manager exports days, waits for the file and downloads it', async () => {
  const made = {
    id: 'x-1', vehicle_id: 'truck', format: 'csv', from_day: '2026-12-01', to_day: '2026-12-31', status: 'pending', requested_by: 'mia', requested_at: '2026-12-28T10:00:00Z',
  }
  let exports: object[] = [{ ...made, id: 'x-0', status: 'failed', expires_at: '2026-12-29T09:00:00Z' }]
  const server = open('manager', {}, {
    'GET /api/v1/exports': () => list(exports)(),
    'POST /api/v1/exports': () => {
      exports = [made, ...exports]
      return Response.json(made, { status: 202 })
    },
  })
  await screen.findByText(/^Try again\. If it fails again/)
  await userEvent.click(screen.getByRole('button', { name: 'Export inspections' }))
  const dialog = within(screen.getByRole('dialog'))
  const submit = () => userEvent.click(dialog.getByRole('button', { name: 'Export inspections' }))
  const setDays = (from: string, to: string) => {
    fireEvent.change(dialog.getByLabelText('First day'), { target: { value: from } })
    fireEvent.change(dialog.getByLabelText('Last day'), { target: { value: to } })
  }
  setDays('2026-12-31', '2026-12-01')
  await submit()
  await dialog.findByText('The last day is before the first.')
  setDays('2025-12-01', '2026-12-02')
  await dialog.findByText('An export can cover up to 366 days.')
  setDays('', '2026-12-31')
  await submit()
  await dialog.findByText('Fill in this field.')
  expect(server.fetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false)
  setDays('2026-12-01', '2026-12-31')
  await userEvent.click(dialog.getByLabelText(/^CSV/))
  await submit()
  await screen.findByText('The export of T-1 is being made. It appears under “Exports”.')
  const sent = server.fetch.mock.calls.find(([, init]) => init?.method === 'POST')!
  expect(JSON.parse(sent[1]!.body as string)).toEqual({ vehicle_id: 'truck', format: 'csv', from_day: '2026-12-01', to_day: '2026-12-31' })
  await screen.findByText('Being made')

  exports = [{ ...made, status: 'ready', inspections: 12, expires_at: '2026-12-29T10:00:00Z' }]
  const link = await screen.findByRole('link', { name: 'Download CSV, Dec 1, 2026 to Dec 31, 2026' }, { timeout: 4000 })
  expect(link.getAttribute('href')).toBe('/api/v1/exports/x-1/file')
  expect(link.closest('tr')!.textContent).toMatch(/12.*Mia Chen, /)
  expect(screen.queryByText('Being made')).toBeNull()
})

test('a manager places a hold with a reason and releases it with another', async () => {
  let now: VehicleHold | null = null
  const server = open('manager', {}, {
    'GET /api/v1/vehicles/truck': () => Response.json({ ...vehicle, hold: now, vehicle_status: now ? 'do_not_operate' : 'ok' }),
    'POST /api/v1/vehicles/truck/holds': () => Response.json(now = hold, { status: 201 }),
    'POST /api/v1/vehicles/truck/holds/hold-1/release': () => {
      now = null
      return Response.json(hold)
    },
  })
  const sent = (url: string) => JSON.parse(server.fetch.mock.calls.find(([to, init]) => to === url && init?.method === 'POST')![1]!.body as string)
  await userEvent.click(await screen.findByRole('button', { name: 'Hold vehicle' }))
  const dialog = () => within(screen.getByRole('dialog'))
  await userEvent.click(dialog().getByRole('button', { name: 'Hold vehicle' }))
  await dialog().findByText('Fill in this field.')
  await userEvent.type(dialog().getByLabelText('Reason'), 'Insurance claim')
  await userEvent.click(dialog().getByRole('button', { name: 'Hold vehicle' }))
  await screen.findByText('T-1 is on hold.')
  expect(sent('/api/v1/vehicles/truck/holds')).toEqual({ reason: 'Insurance claim' })
  await screen.findByText('Do not operate')

  await userEvent.click(screen.getByRole('button', { name: 'Release hold' }))
  dialog().getByText('This does not clear any defect. Only a signed certification does.')
  await userEvent.type(dialog().getByLabelText('Reason'), 'Settled')
  await userEvent.click(dialog().getByRole('button', { name: 'Release hold' }))
  await screen.findByText('The hold on T-1 is released.')
  expect(sent('/api/v1/vehicles/truck/holds/hold-1/release')).toEqual({ reason: 'Settled' })
  await vi.waitFor(() => expect(screen.queryByText('Do not operate')).toBeNull())
})

test('shows the hold that someone else placed in the meantime', async () => {
  let now: VehicleHold | null = null
  open('manager', {}, {
    'GET /api/v1/vehicles/truck': () => Response.json({ ...vehicle, hold: now, vehicle_status: now ? 'do_not_operate' : 'ok' }),
    'POST /api/v1/vehicles/truck/holds': () => {
      now = hold
      return problem(409, 'already_held')
    },
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Hold vehicle' }))
  await userEvent.type(screen.getByLabelText('Reason'), 'Mine')
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Hold vehicle' }))
  expect((await screen.findByRole('alert')).textContent).toBe('There is already a hold on this vehicle. Close this to see it.')
  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  await screen.findByText('A manager placed a hold: Insurance claim')
})

test('a retired vehicle cannot get a hold, and an unknown one is not found', async () => {
  const server = open('manager', { status: 'retired' })
  await screen.findByText('This vehicle is retired.')
  expect(screen.queryByRole('button', { name: 'Hold vehicle' })).toBeNull()
  server.answers['GET /api/v1/vehicles/other'] = () => problem(404, 'not_found')
  window.history.pushState(null, '', '/vehicles/other')
  window.dispatchEvent(new PopStateEvent('popstate'))
  await screen.findByRole('heading', { level: 1, name: 'Page not found' })
})

test('the list shows the status of each vehicle and filters on it', async () => {
  const server = open('mechanic', {})
  server.answers['GET /api/v1/vehicles'] = list([vehicle, { ...vehicle, id: 'held', unit_number: 'T-2', vehicle_status: 'do_not_operate', hold }])
  window.history.pushState(null, '', '/vehicles')
  window.dispatchEvent(new PopStateEvent('popstate'))
  expect((await screen.findByRole('row', { name: /^T-2 / })).textContent).toContain('Do not operate')
  expect(screen.getByRole('row', { name: /^T-1 / }).textContent).toContain('No open defects')
  await userEvent.selectOptions(screen.getByLabelText('Status'), 'Do not operate')
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['T-2'])
  expect(screen.getByRole('link', { name: 'T-2' }).getAttribute('href')).toBe('/vehicles/held')
})
