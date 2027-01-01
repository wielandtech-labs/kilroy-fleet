// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { Role, Vehicle } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const sites = [{ id: 'north', name: 'North yard', time_zone: 'America/Chicago', status: 'active' }, { id: 'south', name: 'South yard', time_zone: 'UTC', status: 'active' }]
const oldSite = { id: 'old', name: 'North yard', time_zone: 'UTC', status: 'retired' }
const types = [{ id: 'tractor', name: 'Tractor', inspection_types: ['pre_trip', 'post_trip'], rule_set: 'fmcsa_396', can_tow: true, can_be_towed: false }]

function vehicle(unit: string, changes: Partial<Vehicle> = {}): Vehicle {
  return {
    id: `id-${unit}`, unit_number: unit, type_id: 'tractor', site_id: 'north', vin: null, serial_number: `S-${unit}`,
    plate: null, meter_unit: 'mi', status: 'active', vehicle_status: 'ok', hold: null, warnings: [], ...changes,
  }
}

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })

function open(path: string, role: Role, answers: Parameters<typeof fakeServer>[1] = {}) {
  const server = fakeServer(userWith(role), {
    'GET /api/v1/sites': list(sites),
    'GET /api/v1/vehicle-types': list(types),
    'GET /api/v1/vehicles': list([vehicle('T-10'), vehicle('T-9', { site_id: 'south' }), vehicle('T-1', { status: 'retired' })]),
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}

const units = () => screen.queryAllByRole('rowheader').map((cell) => cell.textContent)

/** The JSON that was sent with a method to an address. */
function sent(server: ReturnType<typeof open>, method: string, url: string) {
  const call = server.fetch.mock.calls.find(([to, init]) => to === url && init?.method === method)
  return call && JSON.parse(call[1]!.body as string)
}

test('vehicles come from every page, sorted, and can be searched and filtered', async () => {
  open('/vehicles', 'manager', {
    'GET /api/v1/vehicles': (url) => Response.json(url.includes('cursor=more')
      ? { items: [vehicle('T-9', { site_id: 'south', plate: 'ABC 123' })], next_cursor: null }
      : { items: [vehicle('T-10'), vehicle('T-1', { status: 'retired' })], next_cursor: 'more' }),
  })
  await screen.findByText('T-10')
  expect(units()).toEqual(['T-9', 'T-10'])

  await userEvent.selectOptions(screen.getByLabelText('Fleet status'), 'Active and retired')
  expect(units()).toEqual(['T-1', 'T-9', 'T-10'])
  expect(screen.getByRole('row', { name: /^T-1 / }).textContent).toContain('Retired')
  await userEvent.selectOptions(screen.getByLabelText('Site'), 'North yard')
  expect(units()).toEqual(['T-1', 'T-10'])
  await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
  await userEvent.type(screen.getByLabelText(/^Search by unit number/), 'abc')
  await vi.waitFor(() => expect(units()).toEqual(['T-9']))
})

test('a long list is shown a page at a time', async () => {
  open('/vehicles', 'manager', { 'GET /api/v1/vehicles': list(Array.from({ length: 51 }, (_, i) => vehicle(`T-${i + 1}`))) })
  await screen.findByText('T-1')
  expect(units()).toHaveLength(50)
  await userEvent.click(screen.getByRole('button', { name: 'Next' }))
  expect(units()).toEqual(['T-51'])
  await userEvent.type(screen.getByLabelText(/^Search by unit number/), 'T-7')
  await vi.waitFor(() => expect(units()).toEqual(['T-7']))
})

test.each<Role>(['manager', 'mechanic'])('a %s sees vehicles but nothing that changes them', async (role) => {
  open('/vehicles', role)
  await screen.findByText('T-10')
  expect(within(screen.getByRole('main')).queryAllByRole('button').map((button) => button.textContent)).toEqual(['Clear filters'])
  expect(screen.queryByRole('link', { name: 'Import CSV' })).toBeNull()
})

test('a vehicle needs a VIN or a serial number, and an edit can clear a value', async () => {
  const server = open('/vehicles', 'admin', { 'PATCH /api/v1/vehicles/id-T-10': () => Response.json(vehicle('T-10')) })
  await userEvent.click(await screen.findByRole('button', { name: 'Edit T-10' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.clear(dialog.getByLabelText('Serial number'))
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  await dialog.findByText('Enter a VIN or a serial number.')
  await userEvent.type(dialog.getByLabelText('VIN'), '1M8GDM9AXKPO42788') // an O, not a zero
  await dialog.findByText('A VIN has 17 letters and digits, without I, O and Q.')
  await userEvent.clear(dialog.getByLabelText('VIN'))
  await userEvent.type(dialog.getByLabelText('VIN'), '1m8gdm9axkp042788{Enter}')
  await screen.findByText('T-10 is saved.')
  expect(sent(server, 'PATCH', '/api/v1/vehicles/id-T-10')).toEqual({
    unit_number: 'T-10', type_id: 'tractor', site_id: 'north', vin: '1m8gdm9axkp042788', serial_number: '', plate: '', meter_unit: 'mi',
  })
})

test('reactivating says why it was refused', async () => {
  const server = open('/vehicles?status=retired', 'admin', { 'PATCH /api/v1/vehicles/id-T-1': () => problem(409, 'unit_number_taken') })
  await userEvent.click(await screen.findByRole('button', { name: 'Reactivate T-1' }))
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reactivate' }))
  expect((await screen.findByRole('alert')).textContent).toBe('Another active vehicle has this unit number.')
  expect(sent(server, 'PATCH', '/api/v1/vehicles/id-T-1')).toEqual({ status: 'active' })
})

test('without a site or type, an admin is told to add them first', async () => {
  open('/vehicles', 'admin', { 'GET /api/v1/sites': list([]), 'GET /api/v1/vehicle-types': list([]), 'GET /api/v1/vehicles': list([]) })
  expect((await screen.findByRole('link', { name: 'Vehicles need a site. Add one first.' })).getAttribute('href')).toBe('/sites')
  expect(screen.getByRole('link', { name: 'Vehicles need a type. Add one first.' })).toBeDefined()
  expect(screen.queryByRole('button', { name: 'Add a vehicle' })).toBeNull()
})

test('a vehicle type needs an inspection, and saves what was chosen', async () => {
  const server = open('/vehicle-types', 'admin', { 'POST /api/v1/vehicle-types': () => Response.json({ ...types[0], name: 'Bus' }, { status: 201 }) })
  await userEvent.click(await screen.findByRole('button', { name: 'Add a vehicle type' }))
  await userEvent.type(screen.getByLabelText('Name'), 'Bus')
  await userEvent.selectOptions(screen.getByLabelText('Rule set'), 'None')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Choose at least one.')
  await userEvent.click(screen.getByLabelText('Pre-trip'))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Bus is saved.')
  expect(sent(server, 'POST', '/api/v1/vehicle-types')).toEqual({ name: 'Bus', inspection_types: ['pre_trip'], rule_set: 'none', can_tow: false, can_be_towed: false })
})

test('an admin says whether a vehicle type can tow or be towed', async () => {
  const more = (name: string, can_tow: boolean, can_be_towed: boolean) => ({ ...types[0], id: name, name, can_tow, can_be_towed })
  const server = open('/vehicle-types', 'admin', {
    'GET /api/v1/vehicle-types': list([types[0], more('Bus', false, false), more('Dolly', true, true), more('Flatbed', false, true)]),
    'PATCH /api/v1/vehicle-types/tractor': () => Response.json(types[0]),
  })
  for (const [name, towing] of [['Tractor', 'Can tow'], ['Bus', 'None'], ['Dolly', 'Can tow and be towed'], ['Flatbed', 'Can be towed']]) {
    const row = (await screen.findByRole('rowheader', { name })).closest('tr')!
    expect(within(row).getByText(towing)).toBeDefined()
  }
  await userEvent.click(screen.getByRole('button', { name: 'Edit Tractor' }))
  const [tows, towed] = ['Can tow trailers', 'Can be towed'].map((label) => screen.getByLabelText<HTMLInputElement>(label))
  expect([tows.checked, towed.checked]).toEqual([true, false])
  await userEvent.click(tows)
  await userEvent.click(towed)
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Tractor is saved.')
  expect(sent(server, 'PATCH', '/api/v1/vehicle-types/tractor')).toMatchObject({ can_tow: false, can_be_towed: true })
})

test('a site name that is taken can be corrected', async () => {
  open('/sites', 'admin', { 'PATCH /api/v1/sites/north': () => problem(409, 'name_taken') })
  await userEvent.click(await screen.findByRole('button', { name: 'Edit North yard' }))
  expect(screen.getByLabelText<HTMLSelectElement>('Time zone').value).toBe('America/Chicago')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect((await screen.findByRole('alert')).textContent).toBe('This name is already in use.')
})

test('sites can be retired and reactivated, and the list shows active ones first', async () => {
  const server = open('/sites', 'admin', {
    'GET /api/v1/sites': list([...sites, { ...oldSite, name: 'Old yard' }]),
    'PATCH /api/v1/sites/north': () =>
      Response.json({ title: 'Site in use', status: 409, code: 'site_in_use', active_vehicles: 2 }, { status: 409 }),
    'PATCH /api/v1/sites/old': () => Response.json({ ...oldSite, status: 'active' }),
  })
  await screen.findByText('North yard')
  expect(units()).toEqual(['North yard', 'South yard'])
  await userEvent.click(screen.getByRole('button', { name: 'Retire North yard' }))
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Retire' }))
  expect((await screen.findByRole('alert')).textContent)
    .toBe('2 active vehicles are at this site. Move them to another site or retire them first.')
  expect(sent(server, 'PATCH', '/api/v1/sites/north')).toEqual({ status: 'retired' })
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))

  await userEvent.selectOptions(screen.getByLabelText('Fleet status'), 'Retired')
  expect(units()).toEqual(['Old yard'])
  await userEvent.click(screen.getByRole('button', { name: 'Reactivate Old yard' }))
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reactivate' }))
  await screen.findByText('Old yard is active again.')
  expect(sent(server, 'PATCH', '/api/v1/sites/old')).toEqual({ status: 'active' })
})

test('a manager cannot retire a site', async () => {
  open('/sites', 'manager')
  await screen.findByText('North yard')
  expect(within(screen.getByRole('main')).queryAllByRole('button').map((button) => button.textContent)).toEqual(['Clear filters'])
})

test('a retired site cannot be chosen, but the vehicles there still show it', async () => {
  open('/vehicles?status=all', 'admin', {
    'GET /api/v1/sites': list([oldSite, ...sites]),
    'GET /api/v1/vehicles': list([vehicle('T-10'), vehicle('T-1', { status: 'retired', site_id: 'old' })]),
  })
  const choices = () => within(within(screen.getByRole('dialog')).getByLabelText('Site')).getAllByRole('option').map((option) => option.textContent)
  await userEvent.click(await screen.findByRole('button', { name: 'Edit T-10' }))
  expect(choices()).toEqual(['Choose one', 'North yard', 'South yard'])
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))

  expect(screen.getByRole('row', { name: /^T-1 / }).textContent).toContain('North yard')
  await userEvent.click(screen.getByRole('button', { name: 'Edit T-1' }))
  expect(choices()).toEqual(['Choose one', 'North yard', 'South yard', 'North yard (retired)'])
  expect(within(screen.getByRole('dialog')).getByLabelText<HTMLSelectElement>('Site').value).toBe('old')
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))

  await userEvent.selectOptions(screen.getByLabelText('Site'), 'North yard (retired)')
  expect(units()).toEqual(['T-1'])
})

test('if every site is retired, an admin is told to add one', async () => {
  open('/vehicles', 'admin', { 'GET /api/v1/sites': list([oldSite]) })
  await screen.findByRole('link', { name: 'Vehicles need a site. Add one first.' })
  expect(screen.queryByRole('button', { name: 'Add a vehicle' })).toBeNull()
})

const header = 'unit_number,type,site,vin,serial_number,plate,meter_unit'
const upload = async (content: BlobPart) => {
  await userEvent.upload(await screen.findByLabelText('CSV file'), new File([content], 'fleet.csv', { type: 'text/csv' }))
}
const rowOf = (name: string) => within(screen.getByRole('rowheader', { name }).closest('tr')!)
const rejected = (errors: unknown[]) => () =>
  Response.json({ title: 'The file has errors', status: 422, code: 'import_rejected', errors }, { status: 422 })

test('import errors are beside their rows, and nothing can be saved', async () => {
  open('/vehicles/import', 'admin', {
    'POST /api/v1/vehicles/import': rejected([
      { row: 4, column: 'site', message: 'there is no site named "Nroth"' },
      { row: 4, column: 'meter_unit', message: '"miles" is not a meter unit' },
    ]),
  })
  await upload(`${header}\nT-1,Tractor,North yard,,S1,,mi\n\nT-2,Tractor,Nroth,,S2,,miles\n`)
  expect((await screen.findByRole('alert')).textContent).toMatch(/^The file has 2 mistakes/)
  expect(units()).toEqual(['4', '2']) // the rows with mistakes come first
  expect(rowOf('4').getAllByRole('listitem').map((item) => item.textContent)).toEqual([
    'site: there is no site named "Nroth"', 'meter_unit: "miles" is not a meter unit',
  ])
  expect(rowOf('4').getByText('T-2')).toBeDefined()
  expect(rowOf('2').queryByRole('listitem')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
})

test('mistakes in the headers or an empty file are shown too', async () => {
  const server = open('/vehicles/import', 'admin', { 'POST /api/v1/vehicles/import': rejected([{ row: 1, column: 'site', message: 'this column is missing' }]) })
  await upload('unit_number,type\nT-1,Tractor\n')
  await screen.findByText('site: this column is missing')
  expect(units()).toEqual(['1', '2'])

  server.answers['POST /api/v1/vehicles/import'] = rejected([{ row: 1, column: '', message: 'the file is empty' }])
  await upload('')
  await screen.findByText('the file is empty')
  expect(units()).toEqual(['1'])
})

test('a good file is previewed, then saved', async () => {
  const requests: string[] = []
  open('/vehicles/import', 'admin', {
    'POST /api/v1/vehicles/import': (url) => {
      requests.push(url)
      const warnings = [{ row: 3, column: 'vin', message: 'the VIN does not match its check digit' }]
      return Response.json({ dry_run: url.includes('dry_run=true'), created: 2, updated: 0, unchanged: 1, warnings })
    },
  })
  await upload(`${header}\nT-1,Tractor,North yard,,S1,,mi\nT-2,Tractor,North yard,11111111111111112,,,mi\n`)
  await screen.findByText('Add 2 vehicles')
  expect(screen.getByText('Update no vehicles')).toBeDefined()
  expect(units()).toEqual(['3', '2'])
  expect(requests).toEqual(['/api/v1/vehicles/import?dry_run=true'])

  await userEvent.click(screen.getByRole('button', { name: 'Import' }))
  await screen.findByText('The import is saved. Added: 2. Updated: 0.')
  expect(requests[1]).toBe('/api/v1/vehicles/import')
  await screen.findByRole('heading', { level: 1, name: 'Vehicles' })
})

test('a mistake found only while saving is shown as well', async () => {
  const late = rejected([{ row: 2, column: 'site', message: 'there is no site named "North yard"' }])
  open('/vehicles/import', 'admin', {
    'POST /api/v1/vehicles/import': (url) => url.includes('dry_run')
      ? Response.json({ dry_run: true, created: 1, updated: 0, unchanged: 0, warnings: [] })
      : late(),
  })
  await upload(`${header}\nT-1,Tractor,North yard,,S1,,mi\n`)
  await userEvent.click(await screen.findByRole('button', { name: 'Import' }))
  await screen.findByText('site: there is no site named "North yard"')
  expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
})

test('a file that is not UTF-8 is not sent', async () => {
  const server = open('/vehicles/import', 'admin')
  await upload(new Uint8Array([0x54, 0xe9, 0x0a]))
  expect((await screen.findByRole('alert')).textContent).toMatch(/^This file is not in UTF-8/)
  expect(server.fetch.mock.calls.some(([url]) => url.includes('import'))).toBe(false)
})

test('the previewed file is saved, even when a file chosen earlier is read later', async () => {
  const requests: { url: string; body: unknown }[] = []
  open('/vehicles/import', 'admin', {
    'POST /api/v1/vehicles/import': (url, init) => {
      requests.push({ url, body: init?.body })
      return Response.json({ dry_run: url.includes('dry_run'), created: 1, updated: 0, unchanged: 0, warnings: [] })
    },
  })
  const [first, second] = ['T-1', 'T-2'].map((unit) => `${header}\n${unit},Tractor,North yard,,S1,,mi\n`)
  const slow = new File([first], 'first.csv', { type: 'text/csv' })
  let finishReading: (content: ArrayBuffer) => void = () => {}
  slow.arrayBuffer = () => new Promise((resolve) => { finishReading = resolve })
  await userEvent.upload(await screen.findByLabelText('CSV file'), slow)
  await upload(second)
  await screen.findByRole('button', { name: 'Import' })

  finishReading(new TextEncoder().encode(first).buffer)
  await vi.waitFor(() => expect(requests.map(({ body }) => body)).toEqual([second, first])) // the first file is checked last
  expect(rowOf('2').getByText('T-2')).toBeDefined()
  await userEvent.click(screen.getByRole('button', { name: 'Import' }))
  await screen.findByText('The import is saved. Added: 1. Updated: 0.')
  expect(requests[2]).toEqual({ url: '/api/v1/vehicles/import', body: second })
})
