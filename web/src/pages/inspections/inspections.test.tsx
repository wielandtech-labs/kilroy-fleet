// SPDX-License-Identifier: AGPL-3.0-or-later
import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import type { Inspection, InspectionLogEntry, Role, TemplateVersion } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import en from '../../text/en.json'
import { fakeServer, problem, userWith } from '../../test/server.ts'

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })

function entry(id: string, changes: Partial<InspectionLogEntry> = {}): InspectionLogEntry {
  return {
    id, vehicle_id: 't1', site_id: 'north', inspection_type: 'pre_trip', at: '2026-12-28T13:05:00Z', time_zone: 'America/Chicago',
    result: 'no_defects', late: false, driver_id: 'robin', verification_level: 'strong', ...changes,
  }
}

const log = [
  entry('one'),
  entry('two', { late: true, result: 'defects', verification_level: 'rejected', vehicle_id: 't2' }),
  entry('three', { verification_level: undefined }),
  entry('four', { result: 'missed', driver_id: undefined, verification_level: undefined, at: '2026-12-27T14:00:00Z' }),
]

const component = { instructions: '', allowed_answers: ['ok', 'defect'] as ('ok' | 'defect')[], defect_needs_photo: false, default_severity: 'safety' as const, fmcsa_items: [] }
const version: TemplateVersion = {
  id: 'v3', vehicle_type_id: 'tractor', inspection_type: 'pre_trip', number: 3, rule_set: 'none', published_at: '2026-12-01T08:00:00Z',
  zones: [
    { id: 'front', name: 'Front', requires_scan: true, components: [{ ...component, id: 'lights', name: 'Lights' }, { ...component, id: 'horn', name: 'Horn' }] },
    { id: 'rear', name: 'Rear', requires_scan: true, components: [{ ...component, id: 'doors', name: 'Doors' }] },
    { id: 'left', name: 'Left side', requires_scan: true, components: [{ ...component, id: 'tires', name: 'Tires' }] },
    { id: 'cab', name: 'Cab', requires_scan: false, components: [{ ...component, id: 'wipers', name: 'Wipers' }] },
  ],
}

const inspection: Inspection = {
  record: {
    id: 'one', walkaround_id: 'w', vehicle_id: 't1', template_version_id: 'v3',
    scans: [
      { id: 's1', zone_id: 'front', method: 'nfc_secure', raw: 'x', phone_time: '2026-12-28T12:50:00Z', photo_ids: [] },
      { id: 's2', zone_id: 'front', method: 'qr', raw: 'y', phone_time: '2026-12-28T12:51:00Z', photo_ids: [] },
      { id: 's3', zone_id: 'rear', method: 'none', reason: 'tag_missing', phone_time: '2026-12-28T12:52:00Z', photo_ids: ['p1'] },
    ],
    answers: [
      { id: 'a1', component_id: 'lights', result: 'defect', defect: { id: 'd1', note: 'Left low beam is out', photo_ids: ['p2', 'p3'], existing_defect_id: 'd0' } },
      { id: 'a2', component_id: 'horn', result: 'ok' },
      { id: 'a3', component_id: 'doors', result: 'not_applicable' },
      { id: 'a4', component_id: 'tires', result: 'ok' },
      { id: 'a5', component_id: 'wipers', result: 'ok' },
    ],
    signature: { id: 'sig', signer_id: 'robin', signed_at: '2026-12-28T12:55:00Z', statement: 'I inspected this vehicle.' },
  },
  record_sha256: 'ab'.repeat(32), inspection_type: 'pre_trip', verification_level: 'unverified',
  phone_time_at_sync: '2026-12-28T13:00:00Z', received_at: '2026-12-28T13:10:00Z', completed_at: '2026-12-28T13:05:00Z', time_zone: 'America/Chicago',
  verdicts: [
    { scan_id: 's1', scanned_at: '2026-12-28T13:00:00Z', verdict: 'rejected', reasons: ['wrong_zone', 'bad_code'], flags: ['clock_skew', 'counter_order'] },
    { scan_id: 's2', scanned_at: '2026-12-28T13:01:00Z', verdict: 'basic', reasons: [], flags: ['clock_skew'] },
    { scan_id: 's3', scanned_at: '2026-12-28T13:02:00Z', verdict: 'unverified', reasons: ['tag_missing'], flags: ['clock_skew'] },
  ],
  unscanned_zone_ids: ['left'],
  amendments: [{ id: 'm1', author_id: 'mia', created_at: '2026-12-28T15:00:00Z', text: 'It was the right low beam.' }],
}

function open(path: string, role: Role | null, answers: Parameters<typeof fakeServer>[1] = {}) {
  const vehicle = { type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S', plate: null, meter_unit: 'mi', status: 'active', warnings: [] }
  const server = fakeServer(role && userWith(role), {
    'GET /api/v1/sites': list([{ id: 'north', name: 'North yard', time_zone: 'UTC', status: 'active' }]),
    'GET /api/v1/vehicles': list([{ ...vehicle, id: 't1', unit_number: 'T-1' }, { ...vehicle, id: 't2', unit_number: 'T-2', status: 'retired' }]),
    'GET /api/v1/people': list([{ id: 'robin', name: 'Robin Diaz', roles: ['driver'], active: false }, { id: 'mia', name: 'Mia Chen', roles: ['manager'], active: true }]),
    'GET /api/v1/inspection-log': list(log),
    'GET /api/v1/inspections/one': () => Response.json(inspection),
    'GET /api/v1/template-versions/v3': () => Response.json(version),
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}

const asked = (server: ReturnType<typeof open>) => server.fetch.mock.calls
  .map(([url]) => url).filter((url) => url.startsWith('/api/v1/inspection-log')).map((url) => Object.fromEntries(new URL(url, 'http://x').searchParams))
// Newer versions of ICU put a narrow space before AM.
const texts = (cells: HTMLElement[]) => cells.map((cell) => cell.textContent.replaceAll('\u202f', ' '))

test('the list shows submitted and missed inspections', async () => {
  open('/inspections', 'manager')
  const [, ...rows] = await screen.findAllByRole('row')
  expect(rows.map((row) => texts([...row.children] as HTMLElement[]))).toEqual([
    ['Dec 28, 2026, 7:05 AM CST', 'T-1', 'Pre-trip', 'No defects reported', 'Strong', 'Robin Diaz', 'North yard'],
    ['Dec 28, 2026, 7:05 AM CST', 'T-2', 'Pre-trip', 'Defects reported Late', 'Rejected', 'Robin Diaz', 'North yard'],
    ['Dec 28, 2026, 7:05 AM CST', 'T-1', 'Pre-trip', 'No defects reported', 'No scans needed', 'Robin Diaz', 'North yard'],
    ['Due Dec 27, 2026, 8:00 AM CST', 'T-1', 'Pre-trip', 'Missed', '', '', 'North yard'],
  ])
  expect(within(rows[3]).queryByRole('link')).toBeNull() // there is nothing to open
})

const shared = '/inspections?site=north&vehicle=t2&driver=robin&from=2026-12-01&to=2026-12-28&type=pre_trip&result=defects&timing=late&verification=rejected'
const sharedFilters = {
  site_id: 'north', vehicle_id: 't2', driver_id: 'robin', from_day: '2026-12-01', to_day: '2026-12-28',
  inspection_type: 'pre_trip', result: 'defects', late: 'true', verification_level: 'rejected',
}

test('a shared link opens the same list, also after signing in', async () => {
  const server = open(shared, null)
  server.next = userWith('manager')
  await userEvent.type(await screen.findByLabelText('Email address'), 'mia@example.com')
  await userEvent.type(screen.getByLabelText('Password'), 'correct horse')
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  await screen.findAllByRole('row')
  expect(asked(server)).toEqual([sharedFilters])
  expect(window.location.pathname + window.location.search).toBe(shared)
  const label = (name: string) => (screen.getByLabelText(name) as HTMLSelectElement)
  expect(['Vehicle’s site', 'Vehicle', 'Driver', 'Inspection', 'Result', 'Timing', 'Verification'].map((name) => label(name).selectedOptions[0].textContent))
    .toEqual(['North yard', 'T-2 (retired)', 'Robin Diaz (deactivated)', 'Pre-trip', 'Defects reported', 'Late', 'Rejected'])
  expect([label('From day').value, label('To day').value]).toEqual(['2026-12-01', '2026-12-28'])
})

test('filters go into the address, and the way back from an inspection keeps them', async () => {
  const server = open('/inspections', 'manager')
  await screen.findAllByRole('row')
  await userEvent.selectOptions(screen.getByLabelText('Vehicle'), 'T-1')
  fireEvent.change(screen.getByLabelText('From day'), { target: { value: '2026-12-20' } })
  await vi.waitFor(() => expect(asked(server).at(-1)).toEqual({ vehicle_id: 't1', from_day: '2026-12-20' }))
  expect(window.location.search).toBe('?vehicle=t1&from=2026-12-20')
  expect(screen.queryByText(/left out while you filter/)).toBeNull()
  await userEvent.click((await screen.findAllByRole('link', { name: /Dec 28/ }))[0])
  await screen.findByRole('heading', { level: 1, name: 'T-1, Pre-trip' })
  await userEvent.click(screen.getByRole('link', { name: 'All inspections' }))
  await screen.findAllByRole('row')
  expect(window.location.search).toBe('?vehicle=t1&from=2026-12-20')
  await userEvent.selectOptions(screen.getByLabelText('Verification'), 'Strong')
  await screen.findByText(/left out while you filter/)
})

test('an empty list says whether the filters are the reason', async () => {
  open('/inspections', 'manager', { 'GET /api/v1/inspection-log': list([]) })
  await screen.findByText('No inspections yet')
  await userEvent.selectOptions(screen.getByLabelText('Result'), 'Missed')
  await screen.findByText('Nothing matches these filters.')
})

test('a list that cannot be shown can be tried again', async () => {
  let broken = true
  open('/inspections', 'manager', { 'GET /api/v1/people': () => (broken ? problem(403, 'forbidden') : list([])()) })
  await screen.findByRole('alert')
  broken = false
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findAllByRole('row')).toHaveLength(5)
})

test('mechanics have no access', async () => {
  open('/inspections/one', 'mechanic')
  await screen.findByRole('heading', { name: 'You cannot open this page' })
  expect(screen.queryByRole('link', { name: 'Inspections' })).toBeNull()
})

const zone = (name: string) => within(screen.getByRole('heading', { level: 3, name }).closest('li')!)

test('an inspection shows why each zone was verified or not', async () => {
  open('/inspections/one', 'manager')
  await screen.findByRole('heading', { level: 1, name: 'T-1, Pre-trip' })
  screen.getByText(en.level_text.unverified)

  const front = zone('Front')
  const shown = screen.getByRole('heading', { level: 3, name: 'Front' }).closest('li')!.textContent
  for (const text of [en.scan_reason.wrong_zone, en.scan_reason.bad_code, en.scan_flag.counter_order, en.scan_text.basic, 'Secure NFC tag', 'QR code']) {
    expect(shown).toContain(text)
  }
  const scan = texts(front.getAllByRole('definition')).slice(0, 2)
  expect(scan).toEqual(['Dec 28, 2026, 6:50:00 AM CST', 'Dec 28, 2026, 7:00:00 AM CST'])

  zone('Rear').getByText(en.scan_reason.tag_missing)
  zone('Left side').getByText(en.inspection.not_scanned)
  zone('Cab').getByText('No scan needed')
})

test('an inspection shows the times by both clocks, and explains a wrong clock once', async () => {
  open('/inspections/one', 'manager')
  const times = within((await screen.findByRole('heading', { name: 'Times' })).closest('section')!)
  expect(texts(times.getAllByRole('definition'))).toEqual([
    'Dec 28, 2026, 6:55:00 AM CST', 'Dec 28, 2026, 7:05:00 AM CST', 'Dec 28, 2026, 7:00:00 AM CST', 'Dec 28, 2026, 7:10:00 AM CST',
  ])
  times.getByText(/^The phone’s clock was about 10 minutes behind the server’s\./)
  expect(document.body.textContent.split(en.scan_flag.clock_skew)).toHaveLength(2)
})

test('an inspection shows answers, photos, the signature and amendments', async () => {
  open('/inspections/one', 'manager')
  await screen.findByText('Left low beam is out')
  zone('Front').getByText('The driver said that this problem was already reported.')
  expect(screen.getAllByRole('img').map((img) => [img.getAttribute('alt'), img.getAttribute('src')])).toEqual([
    ['Photo of Lights, 1 of 2', '/api/v1/photos/p2'],
    ['Photo of Lights, 2 of 2', '/api/v1/photos/p3'],
    ['Photo of the zone Rear, 1 of 1', '/api/v1/photos/p1'],
  ])
  fireEvent.error(screen.getByRole('img', { name: 'Photo of Lights, 2 of 2' }))
  screen.getByText(/^Photo of Lights, 2 of 2: not here\./)
  expect(screen.getAllByRole('img')).toHaveLength(2)

  screen.getByText('I inspected this vehicle.')
  screen.getByText('ab'.repeat(32))
  screen.getByText('It was the right low beam.')
  screen.getByText(/^Mia Chen, Dec 28, 2026/)
  expect(within(screen.getByRole('main')).queryAllByRole('button')).toEqual([]) // nothing here can be changed
})

test('an inspection says that a photo is missing, and why', async () => {
  const [lights, ...others] = inspection.record.answers
  const answers = [{ ...lights, defect: { id: 'd1', note: 'Left low beam is out', photo_ids: [], no_photo_reason: 'camera_broken' as const } }, ...others]
  open('/inspections/one', 'manager', { 'GET /api/v1/inspections/one': () => Response.json({ ...inspection, record: { ...inspection.record, answers } }) })
  await screen.findByText('Left low beam is out')
  zone('Front').getByText('There is no photo. The driver said that the camera does not work.')
  expect(screen.queryByRole('img', { name: /Lights/ })).toBeNull()
})

test('an inspection can be downloaded as a PDF', async () => {
  open('/inspections/one', 'manager')
  expect((await screen.findByRole('link', { name: 'Download PDF' })).getAttribute('href')).toBe('/api/v1/inspections/one/pdf')
})

test('an inspection without scans or amendments says so', async () => {
  const plain: Inspection = {
    ...inspection, verification_level: undefined, verdicts: [], unscanned_zone_ids: [], amendments: [], record: { ...inspection.record, scans: [] },
    phone_time_at_sync: inspection.received_at,
  }
  open('/inspections/one', 'manager', { 'GET /api/v1/inspections/one': () => Response.json(plain) })
  await screen.findByText(en.level_text.none)
  screen.getByText(en.inspection.no_amendments)
  screen.getByText(/^The phone’s clock and the server’s agreed/)
})

test('an address without an inspection is not found', async () => {
  open('/inspections/nine', 'manager')
  await screen.findByRole('heading', { name: 'Page not found' })
})
