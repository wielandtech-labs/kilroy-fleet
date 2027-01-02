// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, expect, test, vi } from 'vitest'
import type { Certification, Defect, DefectDetail, DefectEvent, User } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'
import { ages, reportedWithin } from './age.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})
beforeEach(() => localStorage.clear())

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })

const mechanic: User = { ...userWith('mechanic'), id: 'kim', name: 'Kim Park' }
const certifier: User = { ...mechanic, permissions: ['certify_repairs'] }

const lights: Defect = {
  id: 'd1', revision: 1, vehicle_id: 't1', component_id: 'lights', zone_name: 'Front', component_name: 'Lights', status: 'open', severity: 'safety',
  reported_at: '2026-12-28T13:05:00Z', reported_by: 'robin', inspection_id: 'i1', note: 'Left low beam is out', photo_ids: ['p1'],
}
const leak: Defect = { id: 'd2', revision: 1, vehicle_id: 't2', status: 'open', severity: 'minor', assignee_id: 'kim', reported_at: '2026-12-27T13:05:00Z', reported_by: 'mia', note: 'Oil under the engine', photo_ids: [] }

const event = (number: number, changes: Partial<DefectEvent>): DefectEvent => ({ number, kind: 'status_changed', actor_id: 'kim', at: '2026-12-28T14:00:00Z', photo_ids: [], ...changes })
const reported = event(1, { kind: 'reported', actor_id: 'robin', status: 'open', severity: 'safety', text: lights.note, photo_ids: ['p1'] })
const detail = (changes: Partial<Defect> = {}, events: DefectEvent[] = [reported], certifications: Certification[] = []): DefectDetail =>
  ({ defect: { ...lights, ...changes }, events, certifications })

const statements = [
  { kind: 'repaired', version: 1, text: 'I certify the repair.' },
  { kind: 'repair_unnecessary', version: 2, text: 'I certify that no repair is needed.' },
]
const signed: Certification = {
  id: 'c1', revision: 1, kind: 'repair_unnecessary', reason: 'Only dirt', statement: 'The old wording.', statement_version: 1,
  signer_id: 'kim', signed_at: '2026-12-28T15:00:00Z', record_sha256: 'ab'.repeat(32),
}

function open(path: string, user: User, answers: Parameters<typeof fakeServer>[1] = {}) {
  const vehicle = { type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S', plate: null, meter_unit: 'mi', status: 'active', warnings: [], vehicle_status: 'open_defects', hold: null }
  const server = fakeServer(user, {
    'GET /api/v1/sites': list([{ id: 'north', name: 'North yard', time_zone: 'America/Chicago', status: 'active' }]),
    'GET /api/v1/vehicles': list([{ ...vehicle, id: 't1', unit_number: 'T-1', vehicle_status: 'do_not_operate' }, { ...vehicle, id: 't2', unit_number: 'T-2' }]),
    'GET /api/v1/people': list([
      { id: 'robin', name: 'Robin Diaz', roles: ['driver'], active: true }, { id: 'mia', name: 'Mia Chen', roles: ['manager'], active: true },
      { id: 'kim', name: 'Kim Park', roles: ['mechanic'], active: true },
    ]),
    'GET /api/v1/defects': list([lights, leak]),
    'GET /api/v1/defect-counts': () => Response.json({ pending: 2, fixed: 7 }),
    'GET /api/v1/defects/d1': () => Response.json(detail()),
    'GET /api/v1/certification-statements': () => Response.json({ statements }),
    ...answers,
  })
  window.history.pushState(null, '', path)
  const view = render(<App />)
  return Object.assign(server, { close: view.unmount })
}

type Server = ReturnType<typeof open>
const bodies = (server: Server, path: string) => server.fetch.mock.calls
  .filter(([url, init]) => url === path && init?.method === 'POST').map(([, init]) => JSON.parse(init!.body as string))
const asked = (server: Server) => server.fetch.mock.calls.map(([url]) => url).filter((url) => url.startsWith('/api/v1/defects?')).map((url) => new URL(url, 'http://x').search)
const button = (name: string) => screen.getByRole('button', { name })

test('the queue keeps the order of the server and asks for what is not resolved', async () => {
  const server = open('/defects', mechanic)
  await screen.findByRole('link', { name: 'T-2' })
  const cards = screen.getAllByRole('listitem').filter((item) => within(item).queryByRole('heading'))
  expect(cards.map((card) => within(card).getByRole('heading').textContent)).toEqual(['T-1, Lights (Front)', 'T-2'])
  expect(cards[0].textContent).toContain('Safety-critical')
  expect(cards[0].textContent.replaceAll('\u202f', ' ')).toContain('Reported Dec 28, 2026, 7:05 AM CST · At North yard')
  expect(cards[1].textContent).toContain('Assigned to you')
  expect(cards[0].textContent).toContain('Vehicle status: Do not operate')
  expect(cards[1].textContent).toContain('Vehicle status: Open defects')
  expect(asked(server)).toEqual(['?status=open&status=in_progress&status=waiting_parts'])
})

test('the queue filters by site, status and assignee, and a defect leads back to it', async () => {
  const server = open('/defects', mechanic)
  await screen.findByRole('link', { name: 'T-2' })
  await userEvent.selectOptions(screen.getByLabelText('Vehicle’s site'), 'North yard')
  await userEvent.selectOptions(screen.getByLabelText('Status'), 'Waiting for parts')
  await userEvent.selectOptions(screen.getByLabelText('Assigned to'), 'Me')
  await waitFor(() => expect(asked(server).at(-1)).toBe('?site_id=north&assignee_id=kim&status=waiting_parts'))
  await userEvent.click(await screen.findByRole('link', { name: /T-1/ }))
  await userEvent.click(await screen.findByRole('link', { name: 'All defects' }))
  await screen.findByRole('link', { name: /T-1/ })
  expect(window.location.search).toBe('?site=north&status=waiting_parts&assigned=me')
})

const countsAsked = (server: Server) => server.fetch.mock.calls.map(([url]) => url).filter((url) => url.startsWith('/api/v1/defect-counts')).map((url) => new URL(url, 'http://x').search)

test('fixed defects show who certified them, when, and the statement', async () => {
  const server = open('/defects?site=north&severity=safety&status=open', mechanic, {
    'GET /api/v1/defects': (url) => list(url.includes('status=resolved') ? [{ ...lights, status: 'resolved', last_certification: signed }] : [lights])(),
  })
  await screen.findByRole('link', { name: /T-1/ })
  expect(screen.queryByText(/^Certified by/)).toBeNull()
  // The numbers are what each tab holds, so they leave out the status, which opening a tab clears.
  await userEvent.click(await screen.findByRole('link', { name: 'Fixed (7)' }))
  expect((await screen.findByText(/^Certified by/)).textContent!.replaceAll('\u202f', ' ')).toBe('Certified by Kim Park, Dec 28, 2026, 9:00 AM CST')
  expect(screen.getByText('The old wording.')).toBeDefined()
  expect(screen.getByText('Reason: Only dirt')).toBeDefined()
  expect(screen.queryByText(/no longer counts/)).toBeNull()
  expect(screen.queryByRole('checkbox')).toBeNull()
  expect(window.location.search).toBe('?tab=fixed&site=north&severity=safety')
  expect(asked(server).at(-1)).toBe('?site_id=north&severity=safety&status=resolved&status=closed&order=newest')
  expect(new Set(countsAsked(server))).toEqual(new Set(['?site_id=north&severity=safety']))
  expect(screen.getByRole('link', { name: 'Fixed (7)' }).getAttribute('aria-current')).toBe('page')
})

test('a reopened defect is pending and still shows its earlier certification', async () => {
  open('/defects', mechanic, { 'GET /api/v1/defects': list([{ ...lights, last_certification: signed }]) })
  await screen.findByText(/^Certified by Kim Park/)
  expect(screen.getByText('The old wording.')).toBeDefined()
  expect(screen.getByText('The defect was reopened after this, so it no longer counts.')).toBeDefined()
  expect(screen.getByRole('link', { name: 'Pending (2)' }).getAttribute('aria-current')).toBe('page')
})

test('a link with just a status opens its tab, which stays when the status is cleared', async () => {
  const server = open('/defects?status=closed', mechanic)
  await screen.findByRole('link', { name: /T-1/ })
  expect(screen.getByRole('link', { name: /^Fixed/ }).getAttribute('aria-current')).toBe('page')
  await userEvent.selectOptions(screen.getByLabelText('Status'), 'All')
  await waitFor(() => expect(asked(server).at(-1)).toBe('?status=resolved&status=closed&order=newest'))
  expect(window.location.search).toBe('?tab=fixed')
})

test('the list and the counts filter by vehicle, component and age', async () => {
  const server = open('/defects', mechanic)
  await screen.findByRole('link', { name: 'T-2' })
  await userEvent.selectOptions(screen.getByLabelText('Vehicle'), 'T-1')
  await userEvent.type(screen.getByLabelText('Component'), 'light')
  await userEvent.selectOptions(screen.getByLabelText('Time since the report'), '7 to 30 days')
  await waitFor(() => expect(asked(server).at(-1)).toContain('component_name=light'))
  for (const query of [asked(server).at(-1), countsAsked(server).at(-1)]) {
    const { vehicle_id, component_name, from, to } = Object.fromEntries(new URLSearchParams(query))
    expect([vehicle_id, component_name]).toEqual(['t1', 'light'])
    expect(Date.parse(to) - Date.parse(from)).toBe(23 * 24 * 60 * 60_000)
  }
})

test('every time of report has exactly one age', () => {
  const now = Date.parse('2026-12-28T12:00:00Z')
  for (const days of [-1, 0, 0.5, 1, 6.9, 7, 29, 30, 400]) {
    const at = new Date(now - days * 24 * 60 * 60_000).toISOString()
    const fitting = ages.filter((age) => {
      const { from, to } = reportedWithin(age, now)
      return (!from || at >= from) && (!to || at < to)
    })
    expect(fitting, `${days} days`).toHaveLength(1)
  }
})

test('several defects are assigned at once, and one that changed stays selected', async () => {
  let isOutdated = true
  const server = open('/defects', { ...userWith('manager'), id: 'mia', name: 'Mia Chen' }, {
    'GET /api/v1/defects': () => list([lights, isOutdated ? leak : { ...leak, revision: 5 }])(),
    'POST /api/v1/defects/d1/assignee': () => Response.json(detail({ assignee_id: 'kim', revision: 2 })),
    'POST /api/v1/defects/d2/assignee': (_, init) => {
      if (JSON.parse(init!.body as string).revision === 5) return Response.json(detail({ ...leak, revision: 6 }))
      isOutdated = false
      return problem(409, 'defect_changed')
    },
  })
  const vehiclesRead = () => server.fetch.mock.calls.filter(([url]) => url.startsWith('/api/v1/vehicles')).length
  await userEvent.click(await screen.findByRole('button', { name: 'Assign 0 defects' }))
  await screen.findByText('Select at least one defect.')
  await screen.findByText('Choose a person, or nobody.')
  expect(within(screen.getByLabelText('Assign the selected to')).getAllByRole('option').map((option) => option.textContent))
    .toEqual(['Choose one', 'Kim Park', 'Mia Chen', 'Nobody']) // no drivers

  await screen.findByRole('checkbox', { name: 'Select T-1, Lights (Front): Left low beam is out' })
  await userEvent.click(screen.getByLabelText('Select all on this page'))
  await userEvent.selectOptions(screen.getByLabelText('Assign the selected to'), 'Kim Park')
  await userEvent.click(button('Assign 2 defects'))
  await screen.findByText('1 defect is assigned to Kim Park.')
  await screen.findByText('1 defect changed in the meantime and was not assigned. The list is up to date now.')
  await waitFor(() => expect(vehiclesRead()).toBe(2)) // their status can have changed too
  await userEvent.click(button('Assign 1 defect'))
  await screen.findByRole('button', { name: 'Assign 0 defects' })
  expect(bodies(server, '/api/v1/defects/d1/assignee')).toEqual([{ revision: 1, assignee_id: 'kim' }])
  expect(bodies(server, '/api/v1/defects/d2/assignee')).toEqual([{ revision: 1, assignee_id: 'kim' }, { revision: 5, assignee_id: 'kim' }])
})

test('defects are taken from whoever has them, and a lost connection says so', async () => {
  const server = open('/defects', mechanic, {
    'POST /api/v1/defects/d1/assignee': () => { throw new TypeError('no connection') },
  })
  await userEvent.click(await screen.findByLabelText('Select all on this page'))
  await userEvent.selectOptions(screen.getByLabelText('Assign the selected to'), 'Nobody')
  await userEvent.click(button('Assign 2 defects'))
  await screen.findByText(/^Not every defect was assigned\./)
  expect(bodies(server, '/api/v1/defects/d1/assignee')).toEqual([{ revision: 1 }])
  expect(bodies(server, '/api/v1/defects/d2/assignee')).toEqual([])
  expect(button('Assign 2 defects')).toBeDefined()
})

test('one tap starts, pauses, resumes and stops work, and the keyboard stays in place', async () => {
  let current = detail()
  const server = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/status': (_, init) => {
      const { status } = JSON.parse(init!.body as string)
      const revision = current.defect.revision + 1
      current = detail({ status, revision }, [...current.events, event(revision, { status })])
      return Response.json(current)
    },
  })
  for (const [tap, next] of [['Start work', 'Pause to wait for parts'], ['Pause to wait for parts', 'Resume work'], ['Resume work', 'Pause to wait for parts']]) {
    await userEvent.click(await screen.findByRole('button', { name: tap }))
    expect(document.activeElement).toBe(await screen.findByRole('button', { name: next }))
  }
  await userEvent.click(button('Stop work'))
  await screen.findByRole('button', { name: 'Start work' })
  expect(bodies(server, '/api/v1/defects/d1/status')).toEqual([
    { revision: 1, status: 'in_progress' }, { revision: 2, status: 'waiting_parts' }, { revision: 3, status: 'in_progress' }, { revision: 4, status: 'open' },
  ])
  const history = within(screen.getByRole('heading', { name: 'History' }).parentElement!).getAllByRole('listitem').map((item) => item.querySelector('strong')?.textContent).filter(Boolean)
  expect(history).toEqual(['Kim Park stopped work.', 'Kim Park resumed work.', 'Kim Park paused the work to wait for parts.', 'Kim Park started work.', 'Robin Diaz reported the defect.'])
})

test('a defect without a photo says why', async () => {
  const reason = { photo_ids: [], no_photo_reason: 'camera_blocked' as const }
  open('/defects/d1', mechanic, { 'GET /api/v1/defects/d1': () => Response.json(detail(reason, [{ ...reported, ...reason }])) })
  const shown = await screen.findAllByText('There is no photo. The driver said that the app may not use the camera.')
  expect(shown).toHaveLength(2) // in the report and in the history
  expect(screen.queryByRole('img', { name: /Photo of/ })).toBeNull()
})

test('a mechanic takes a defect and gives it back', async () => {
  let assignee: string | undefined
  const server = open('/defects/d1', mechanic, {
    'POST /api/v1/defects/d1/assignee': (_, init) => {
      assignee = JSON.parse(init!.body as string).assignee_id
      return Response.json(detail({ assignee_id: assignee, revision: 2 }))
    },
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Assign to me' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Remove me' }))
  await screen.findByRole('button', { name: 'Assign to me' })
  expect(bodies(server, '/api/v1/defects/d1/assignee')).toEqual([{ revision: 1, assignee_id: 'kim' }, { revision: 2 }])
})

test('typed notes survive closing the page, and go away once recorded', async () => {
  const server = open('/defects/d1', mechanic)
  await userEvent.type(await screen.findByLabelText('Work done'), 'Replaced the bulb')
  await userEvent.click(button('Add a part'))
  await userEvent.type(screen.getByLabelText('Part 1'), 'H11 bulb')
  await userEvent.type(screen.getByLabelText('Labor hours'), '0.5')
  await userEvent.type(screen.getByLabelText('Meter reading'), '184230')
  server.close()

  const again = open('/defects/d1', mechanic, {
    'POST /api/v1/defects/d1/work': () => Response.json(detail({ revision: 2 }, [
      reported, event(2, { kind: 'work_recorded', text: 'Replaced the bulb', work: { parts: [{ name: 'H11 bulb', quantity: 1 }], labor_hours: 0.5, meter_reading: 184230, meter_unit: 'mi' } }),
    ])),
  })
  expect((await screen.findByLabelText<HTMLTextAreaElement>('Work done')).value).toBe('Replaced the bulb')
  expect(screen.getByLabelText<HTMLInputElement>('Part 1').value).toBe('H11 bulb')
  await userEvent.click(button('Record work'))
  await screen.findByText('Parts: 1 × H11 bulb')
  expect(screen.getByText('Labor hours: 0.5')).toBeDefined()
  expect(screen.getByText('Meter reading: 184,230 mi')).toBeDefined()
  expect(bodies(again, '/api/v1/defects/d1/work')).toEqual([
    { revision: 1, description: 'Replaced the bulb', parts: [{ name: 'H11 bulb', quantity: 1 }], labor_hours: 0.5, meter_reading: 184230, photo_ids: [] },
  ])
  expect(screen.getByLabelText<HTMLTextAreaElement>('Work done').value).toBe('')
  expect(localStorage).toHaveLength(0)
})

test('another user of the same browser does not get the notes', async () => {
  const server = open('/defects/d1', mechanic)
  await userEvent.type(await screen.findByLabelText('Work done'), 'Replaced the bulb')
  server.close()
  open('/defects/d1', { ...mechanic, id: 'lee' })
  expect((await screen.findByLabelText<HTMLTextAreaElement>('Work done')).value).toBe('')
})

test('a wrong number is named, not dropped', async () => {
  const server = open('/defects/d1', mechanic)
  await userEvent.type(await screen.findByLabelText('Work done'), 'x')
  await userEvent.type(screen.getByLabelText('Labor hours'), '1001')
  await userEvent.type(screen.getByLabelText('Meter reading'), '184,230')
  await userEvent.click(button('Add a part'))
  await userEvent.type(screen.getByLabelText('Part 1'), 'Hose')
  await userEvent.clear(screen.getByLabelText('Quantity'))
  await userEvent.type(screen.getByLabelText('Quantity'), '0')
  await userEvent.click(button('Record work'))
  await screen.findByText('Enter a number from 0 to 1,000, such as 1.5, without commas.')
  expect(screen.getByText('Enter a number from 0 to 1,000,000,000, such as 1.5, without commas.')).toBeDefined()
  expect(screen.getByText('Enter a number above 0, such as 2.')).toBeDefined()
  expect(bodies(server, '/api/v1/defects/d1/work')).toEqual([])
})

test('a change by someone else keeps the notes and shows the latest defect', async () => {
  let current = detail()
  open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/work': () => problem(409, 'defect_changed'),
  })
  await userEvent.type(await screen.findByLabelText('Work done'), 'Replaced the bulb')
  current = detail({ revision: 2 }, [reported, event(2, { kind: 'commented', actor_id: 'mia', text: 'Use the bulbs from shelf 4' })])
  await userEvent.click(button('Record work'))
  expect((await screen.findByRole('alert')).textContent).toMatch(/^This defect changed in the meantime/)
  await screen.findByText('Use the bulbs from shelf 4')
  expect(screen.getByLabelText<HTMLTextAreaElement>('Work done').value).toBe('Replaced the bulb')
})

test('notes can be discarded, after a question', async () => {
  open('/defects/d1', mechanic)
  await userEvent.type(await screen.findByLabelText('Work done'), 'Wrong truck')
  await userEvent.click(button('Discard these notes'))
  await userEvent.click(button('Discard'))
  expect(screen.getByLabelText<HTMLTextAreaElement>('Work done').value).toBe('')
  expect(localStorage).toHaveLength(0)
})

test('photos that the server has deleted by now leave the notes', async () => {
  const week = 7 * 24 * 60 * 60_000
  localStorage.setItem('kilroy-draft:work:kim:d1', JSON.stringify({ description: 'Old notes', photos: [{ id: 'old', sentAt: Date.now() - week }] }))
  open('/defects/d1', mechanic)
  await screen.findByText('The photos of this note were not recorded in time and are gone. Add them again.')
  expect(screen.getByLabelText<HTMLTextAreaElement>('Work done').value).toBe('Old notes')
  expect(screen.queryByRole('img', { name: 'Photo 1' })).toBeNull()
})

test('a file that is not a photo says so', async () => {
  vi.stubGlobal('createImageBitmap', async () => { throw new Error('unreadable') })
  open('/defects/d1', mechanic)
  await userEvent.upload(await screen.findByLabelText('Add photos'), new File(['x'], 'x.png', { type: 'image/png' }))
  await screen.findByText('A file could not be read as a photo. Choose a different one.')
})

test('without the permission there is no button to certify, but a line on who can', async () => {
  open('/defects/d1', mechanic)
  await screen.findByText(/Only people whom an admin gave the permission to certify repairs can do that\./)
  expect(screen.queryByRole('button', { name: 'Certify' })).toBeNull()
})

test('certifying shows the statement in full, asks for the password and resolves', async () => {
  let confirmed = false
  const server = open('/defects/d1', certifier, {
    'POST /api/v1/password/confirm': (_, init) => {
      confirmed = JSON.parse(init!.body as string).password === 'right'
      return confirmed ? new Response(null, { status: 204 }) : problem(403, 'invalid_credentials')
    },
    'POST /api/v1/defects/d1/certifications': () => confirmed
      ? Response.json(detail({ status: 'resolved', revision: 2 }, [reported, event(2, { status: 'resolved', certification_id: 'c1' })], [signed]))
      : problem(403, 'confirmation_needed'),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Certify' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Sign' }))
  await screen.findByText('Choose one')
  await userEvent.click(screen.getByLabelText('The defect is repaired'))
  await screen.findByText('I certify the repair.')
  await userEvent.click(screen.getByLabelText('No repair is needed'))
  await screen.findByText('I certify that no repair is needed.')
  expect(screen.queryByText('I certify the repair.')).toBeNull()
  await userEvent.type(screen.getByLabelText('Why no repair is needed'), 'Only dirt')
  await userEvent.click(screen.getByRole('button', { name: 'Sign' }))

  const password = await screen.findByLabelText('Your password')
  expect(document.activeElement).toBe(password)
  await userEvent.type(password, 'wrong{Enter}')
  await screen.findByText('The password is wrong.')
  expect(JSON.stringify({ ...localStorage })).not.toContain('wrong')
  await userEvent.clear(password)
  await userEvent.type(password, 'right{Enter}')

  await screen.findByText('The old wording.')
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Certification' }))
  expect(screen.queryByRole('button', { name: 'Certify' })).toBeNull()
  expect(screen.queryByLabelText('Work done')).toBeNull()
  expect(bodies(server, '/api/v1/defects/d1/certifications').at(-1)).toEqual({ revision: 1, kind: 'repair_unnecessary', statement_version: 2, reason: 'Only dirt' })
  expect(localStorage).toHaveLength(0)
})

test('someone with a work account confirms there, and keeps the reason', async () => {
  open('/defects/d1', certifier, { 'POST /api/v1/defects/d1/certifications': () => problem(403, 'work_account_confirmation_needed') })
  await userEvent.click(await screen.findByRole('button', { name: 'Certify' }))
  await userEvent.click(await screen.findByLabelText('No repair is needed'))
  await userEvent.type(screen.getByLabelText('Why no repair is needed'), 'Only dirt')
  await userEvent.click(screen.getByRole('button', { name: 'Sign' }))
  const link = await screen.findByRole('link', { name: 'Confirm with your work account' })
  expect(new URL(link.getAttribute('href')!, 'https://kilroy.example.com').search).toBe('?return_to=%2Fdefects%2Fd1&confirm=true')
  expect(screen.queryByLabelText('Your password')).toBeNull()
  expect(Object.values(localStorage)).toEqual([JSON.stringify({ reason: 'Only dirt' })])
  localStorage.clear()
})

test('the status of the vehicle is read again after its defect changed', async () => {
  let current = detail()
  const vehicle = { id: 't1', unit_number: 'T-1', type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S', plate: null, meter_unit: 'mi', status: 'active', warnings: [], hold: null }
  open('/defects/d1', mechanic, {
    'GET /api/v1/vehicles': () => list([{ ...vehicle, vehicle_status: current.defect.severity === 'safety' ? 'do_not_operate' : 'open_defects' }])(),
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/status': () => problem(409, 'defect_changed'),
    'POST /api/v1/defects/d1/assignee': () => Response.json(current),
  })
  await screen.findByText('Do not operate')
  expect(screen.getByRole('link', { name: 'Open the vehicle' }).getAttribute('href')).toBe('/vehicles/t1')
  current = detail({ severity: 'minor', revision: 2 })
  await userEvent.click(button('Start work'))
  await screen.findByText('Open defects')

  current = detail({ severity: 'safety', revision: 3 })
  await userEvent.click(button('Assign to me')) // any answer from the server counts
  await screen.findByText('Do not operate')
})

test('a new wording is shown before anyone signs it', async () => {
  let latest = statements
  const server = open('/defects/d1', certifier, {
    'GET /api/v1/certification-statements': () => Response.json({ statements: latest }),
    'POST /api/v1/defects/d1/certifications': () => problem(409, 'statement_changed'),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Certify' }))
  await userEvent.click(await screen.findByLabelText('The defect is repaired'))
  latest = [{ ...statements[0], version: 2, text: 'I certify the whole repair.' }, statements[1]]
  await userEvent.click(screen.getByRole('button', { name: 'Sign' }))
  await screen.findByText('I certify the whole repair.')
  await screen.findByText('The wording of the statement changed. Read it again before you sign.')
  await userEvent.click(screen.getByRole('button', { name: 'Sign' }))
  await waitFor(() => expect(bodies(server, '/api/v1/defects/d1/certifications').map((body) => body.statement_version)).toEqual([1, 2]))
})

test('nobody signs a history that they did not see', async () => {
  let current = detail()
  open('/defects/d1', certifier, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/certifications': () => problem(409, 'defect_changed'),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Certify' }))
  await userEvent.click(await screen.findByLabelText('The defect is repaired'))
  current = detail({ revision: 2 }, [reported, event(2, { kind: 'still_present', actor_id: 'robin', text: 'Out again' })])
  await userEvent.click(screen.getByRole('button', { name: 'Sign' }))
  await screen.findByText('Out again')
  await screen.findByText(/it was not signed again/)
  expect(screen.queryByLabelText('The defect is repaired')).toBeNull()
})

test('notes that were not recorded are pointed out before signing', async () => {
  open('/defects/d1', certifier)
  await userEvent.type(await screen.findByLabelText('Work done'), 'Replaced the bulb')
  await userEvent.click(button('Certify'))
  await screen.findByText(/Once you sign, they cannot be added\./)
})

test('a reopened defect keeps its certification, marked as not counting', async () => {
  const events = [reported, event(2, { status: 'resolved', certification_id: 'c1' }), event(3, { status: 'open', actor_id: 'mia', text: 'Out again' })]
  open('/defects/d1', mechanic, { 'GET /api/v1/defects/d1': () => Response.json(detail({ revision: 3 }, events, [signed])) })
  await screen.findByText('The defect was reopened after this, so it no longer counts.')
  expect(screen.getByText('Mia Chen reopened the defect.')).toBeDefined()
})

test('earlier defects of the same component are listed, the latest first', async () => {
  const older = (id: string, at: string): Defect => ({ ...lights, id, reported_at: at, status: 'closed', note: `Note ${id}` })
  const server = open('/defects/d1', mechanic, { 'GET /api/v1/defects': list([older('a', '2026-11-01T10:00:00Z'), older('b', '2026-12-01T10:00:00Z')]) })
  await screen.findByText('Note a')
  expect(screen.getAllByText(/^Note /).map((note) => note.textContent)).toEqual(['Note b', 'Note a'])
  expect(Object.fromEntries(new URLSearchParams(asked(server)[0]))).toMatchObject({ vehicle_id: 't1', component_id: 'lights', to: lights.reported_at })
})

test('a driver who may certify can read and sign defects, and nothing else', async () => {
  const driver: User = { ...userWith('driver'), id: 'robin', name: 'Robin Diaz', permissions: ['certify_repairs'] }
  const server = open('/defects/d1', driver, {
    'GET /api/v1/people': () => problem(403, 'forbidden'),
    'GET /api/v1/defects/d1': () => Response.json(detail({ assignee_id: 'kim' })),
  })
  await screen.findByRole('button', { name: 'Certify' })
  expect(screen.getByText('Another user')).toBeDefined()
  expect(screen.queryByRole('button', { name: 'Start work' })).toBeNull()
  expect(screen.queryByLabelText('Work done')).toBeNull()
  expect(screen.queryByRole('link', { name: 'Open the inspection' })).toBeNull()
  expect(within(screen.getByRole('navigation')).getAllByRole('link').map((link) => link.textContent)).toEqual(['Home', 'Defects'])
  expect(server.fetch.mock.calls.some(([url]) => url.startsWith('/api/v1/people'))).toBe(false)
})

const recorded = () => Response.json(detail({ revision: 2 }, [reported, event(2, { kind: 'work_recorded', text: 'Replaced the bulb', work: { parts: [] } })]))

/** Answers only when told to. */
function slow() {
  let answer: (response: Response) => void = () => {}
  const response = new Promise<Response>((resolve) => { answer = resolve })
  return { response, answer }
}

test('notes whose answer got lost cannot be recorded twice', async () => {
  let current = detail()
  const server = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/work': () => { throw new TypeError('no connection') },
  })
  await userEvent.type(await screen.findByLabelText('Work done'), 'Replaced the bulb')
  await userEvent.click(button('Record work'))
  await screen.findByText(/^The server did not answer/)
  server.close()

  // The server did save them, which the page shows when it opens again.
  current = await recorded().json()
  const again = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/work': (_, init) => JSON.parse(init!.body as string).revision === 1 ? problem(409, 'defect_changed') : recorded(),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Record work' }))
  await screen.findByText(/it may already hold what you sent/)
  expect(bodies(again, '/api/v1/defects/d1/work').map((body) => body.revision)).toEqual([1])
  await userEvent.click(button('Record work')) // after reading that, it is a decision
  await waitFor(() => expect(bodies(again, '/api/v1/defects/d1/work').map((body) => body.revision)).toEqual([1, 2]))
})

test('notes that are being recorded cannot change, and do not come back after leaving the page', async () => {
  const { response, answer } = slow()
  open('/defects/d1', mechanic, { 'POST /api/v1/defects/d1/work': () => response })
  const work = await screen.findByLabelText<HTMLTextAreaElement>('Work done')
  await userEvent.type(work, 'Replaced the bulb')
  await userEvent.click(button('Record work'))
  await userEvent.type(work, ' and more')
  await userEvent.click(button('Add a part'))
  await userEvent.click(button('Discard these notes'))
  expect(work.value).toBe('Replaced the bulb')
  expect(screen.queryByLabelText('Part 1')).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()

  await userEvent.click(screen.getByRole('link', { name: 'All defects' }))
  await screen.findByRole('link', { name: 'T-2' })
  expect(localStorage).toHaveLength(1)
  answer(recorded())
  await waitFor(() => expect(localStorage).toHaveLength(0))
})

test('leaving asks first while photos are on their way, and they cannot join other notes', async () => {
  const { response, answer } = slow()
  vi.stubGlobal('createImageBitmap', async () => ({ width: 1, height: 1, close: () => {} }))
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ fillRect: () => {}, drawImage: () => {} } as never)
  vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation((done) => done(new Blob(['jpeg'])))
  const server = open('/defects/d1', mechanic)
  const answered = server.fetch.getMockImplementation()!
  server.fetch.mockImplementation(async (url, init) => (init?.method === 'PUT' ? response : answered(url, init)))
  await userEvent.type(await screen.findByLabelText('Work done'), 'Wrong truck')
  await userEvent.upload(screen.getByLabelText('Add photos'), new File(['x'], 'x.png', { type: 'image/png' }))
  await screen.findByText('Sending 1 photo…')
  await userEvent.click(button('Discard these notes'))
  expect(screen.queryByRole('dialog')).toBeNull()
  await userEvent.click(screen.getByRole('link', { name: 'All defects' }))
  await screen.findByRole('dialog', { name: 'Leave without saving?' })
  await userEvent.click(button('Stay here'))
  answer(new Response(null, { status: 204 }))
  await screen.findByRole('img', { name: 'Photo 1' })
  vi.restoreAllMocks()
})

test('a slow answer does not bring back the state before a change', async () => {
  const { response, answer } = slow()
  let reads = 0
  open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => (++reads === 1 ? Response.json(detail()) : response),
    'POST /api/v1/defects/d1/status': () => Response.json(detail({ status: 'in_progress', revision: 2 })),
  })
  await screen.findByRole('button', { name: 'Start work' })
  window.dispatchEvent(new Event('visibilitychange')) // the user comes back to the tab
  await waitFor(() => expect(reads).toBe(2))
  await userEvent.click(button('Start work'))
  await screen.findByRole('button', { name: 'Pause to wait for parts' })
  answer(Response.json(detail()))
  await new Promise((resolve) => { setTimeout(resolve, 50) })
  expect(screen.queryByRole('button', { name: 'Start work' })).toBeNull()
})

const manager: User = { ...userWith('manager'), id: 'mia', name: 'Mia Chen' }
const resolvedEvents = [reported, event(2, { status: 'resolved', certification_id: 'c1' })]

test.each(['resolved', 'closed'] as const)('a %s defect is reopened with a reason, and its certification stays', async (status) => {
  const server = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(detail({ status, revision: 2 }, resolvedEvents, [signed])),
    'POST /api/v1/defects/d1/status': () => Response.json(
      detail({ revision: 3 }, [...resolvedEvents, event(3, { status: 'open', text: 'Out again' })], [signed]),
    ),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Reopen' }))
  await userEvent.type(screen.getByLabelText('Why it is reopened'), '  ')
  await userEvent.click(button('Reopen defect'))
  await screen.findByText('Fill in this field.')
  expect(bodies(server, '/api/v1/defects/d1/status')).toEqual([])
  await userEvent.type(screen.getByLabelText('Why it is reopened'), 'Out again')
  await userEvent.click(button('Reopen defect'))

  await screen.findByText('Kim Park reopened the defect.')
  expect(bodies(server, '/api/v1/defects/d1/status')).toEqual([{ revision: 2, status: 'open', reason: 'Out again' }])
  expect(screen.getByText('The old wording.')).toBeDefined()
  expect(screen.getByText('The defect was reopened after this, so it no longer counts.')).toBeDefined()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Progress' }))
  expect(localStorage).toHaveLength(0)
})

test('a mechanic can raise the severity, and sees no way to lower it', async () => {
  const minor = detail({ severity: 'minor' })
  const server = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(minor),
    'POST /api/v1/defects/d1/severity': () => Response.json(detail({ revision: 2 }, [reported, event(2, { kind: 'severity_changed', severity: 'safety' })])),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Raise severity' }))
  await userEvent.click(button('Raise to safety-critical'))
  await screen.findByText('Kim Park changed the severity to “Safety-critical”.')
  expect(bodies(server, '/api/v1/defects/d1/severity')).toEqual([{ revision: 1, severity: 'safety' }])
  expect(screen.queryByRole('button', { name: /severity/i })).toBeNull()
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Progress' }))
})

test.each([['manager', manager], ['admin', { ...userWith('admin'), id: 'ada', name: 'Ada' }]] as const)('a %s lowers the severity, with a reason', async (_, user) => {
  const server = open('/defects/d1', user, {
    'POST /api/v1/defects/d1/severity': () => Response.json(detail({ severity: 'minor', revision: 2 })),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Lower severity' }))
  await userEvent.click(button('Lower to minor'))
  await screen.findByText('Fill in this field.')
  await userEvent.type(screen.getByLabelText('Why it is not safety-critical'), 'Only the lens')
  await userEvent.click(button('Lower to minor'))
  await screen.findByRole('button', { name: 'Raise severity' })
  expect(bodies(server, '/api/v1/defects/d1/severity')).toEqual([{ revision: 1, severity: 'minor', reason: 'Only the lens' }])
})

test('the severity of a resolved defect cannot change, but anyone in the shop can comment on it', async () => {
  const server = open('/defects/d1', manager, {
    'GET /api/v1/defects/d1': () => Response.json(detail({ status: 'resolved', revision: 2 }, resolvedEvents, [signed])),
    'POST /api/v1/defects/d1/comments': () => Response.json(
      detail({ status: 'resolved', revision: 3 }, [...resolvedEvents, event(3, { kind: 'commented', actor_id: 'mia', text: 'Watch this one' })], [signed]),
    ),
  })
  await userEvent.type(await screen.findByLabelText('Comment'), 'Watch this one')
  expect(screen.queryByRole('button', { name: /severity/i })).toBeNull()
  await userEvent.click(button('Add comment'))
  await screen.findByText('Mia Chen commented.')
  expect(screen.getByLabelText<HTMLTextAreaElement>('Comment').value).toBe('')
  expect(bodies(server, '/api/v1/defects/d1/comments')).toEqual([{ revision: 2, text: 'Watch this one' }])
  expect(localStorage).toHaveLength(0)
})

test('typed reasons and comments survive closing the page, each on its own', async () => {
  let current = detail()
  const answers = { 'GET /api/v1/defects/d1': () => Response.json(current) }
  let page = open('/defects/d1', manager, answers)
  await userEvent.type(await screen.findByLabelText('Comment'), 'Ask the dealer')
  await userEvent.click(button('Lower severity'))
  await userEvent.type(screen.getByLabelText('Why it is not safety-critical'), 'Only the lens')
  page.close()

  page = open('/defects/d1', manager, answers)
  expect((await screen.findByLabelText<HTMLTextAreaElement>('Comment')).value).toBe('Ask the dealer')
  await userEvent.click(button('Lower severity'))
  expect(screen.getByLabelText<HTMLTextAreaElement>('Why it is not safety-critical').value).toBe('Only the lens')
  page.close()

  current = detail({ status: 'resolved', revision: 2 }, resolvedEvents, [signed])
  page = open('/defects/d1', manager, answers)
  await userEvent.click(await screen.findByRole('button', { name: 'Reopen' }))
  expect(screen.getByLabelText<HTMLTextAreaElement>('Why it is reopened').value).toBe('')
  await userEvent.type(screen.getByLabelText('Why it is reopened'), 'Out again')
  page.close()

  open('/defects/d1', manager, answers)
  await userEvent.click(await screen.findByRole('button', { name: 'Reopen' }))
  expect(screen.getByLabelText<HTMLTextAreaElement>('Why it is reopened').value).toBe('Out again')
})

test('a decision on an outdated page is not saved, and the reason is kept', async () => {
  let current = detail()
  const server = open('/defects/d1', manager, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/severity': () => problem(409, 'defect_changed'),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Lower severity' }))
  await userEvent.type(screen.getByLabelText('Why it is not safety-critical'), 'Only the lens')
  current = detail({ revision: 2 }, [reported, event(2, { kind: 'commented', text: 'The bracket is cracked too' })])
  window.dispatchEvent(new Event('visibilitychange')) // the page reads the defect again behind the dialog
  await screen.findByText('The bracket is cracked too')
  await userEvent.click(button('Lower to minor'))
  await screen.findByText(/^This defect changed in the meantime/)
  expect(bodies(server, '/api/v1/defects/d1/severity').map((body) => body.revision)).toEqual([1])
  expect(screen.queryByRole('dialog')).toBeNull()
  await userEvent.click(button('Lower severity'))
  expect(screen.getByLabelText<HTMLTextAreaElement>('Why it is not safety-critical').value).toBe('Only the lens')
})

test('a comment whose answer got lost cannot be added twice', async () => {
  let current = detail()
  const lost = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/comments': () => { throw new TypeError('no connection') },
  })
  await userEvent.type(await screen.findByLabelText('Comment'), 'Ask the dealer')
  await userEvent.click(button('Add comment'))
  await screen.findByText(/^The server did not answer/)
  lost.close()

  current = detail({ revision: 2 }, [reported, event(2, { kind: 'commented', text: 'Ask the dealer' })])
  const again = open('/defects/d1', mechanic, {
    'GET /api/v1/defects/d1': () => Response.json(current),
    'POST /api/v1/defects/d1/comments': () => problem(409, 'defect_changed'),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Add comment' }))
  await screen.findByText(/it may already hold what you sent/)
  expect(bodies(again, '/api/v1/defects/d1/comments').map((body) => body.revision)).toEqual([1])
})

test('someone who can only certify can neither reopen nor comment', async () => {
  const driver: User = { ...userWith('driver'), id: 'robin', name: 'Robin Diaz', permissions: ['certify_repairs'] }
  open('/defects/d1', driver, { 'GET /api/v1/defects/d1': () => Response.json(detail({ status: 'resolved', revision: 2 }, resolvedEvents, [signed])) })
  await screen.findByText('The old wording.')
  expect(screen.queryByRole('button', { name: 'Reopen' })).toBeNull()
  expect(screen.queryByLabelText('Comment')).toBeNull()
})
