// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { Role, Tag, VehicleZone } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open, and cannot save files.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
  URL.createObjectURL = () => 'blob:labels'
  URL.revokeObjectURL = () => {}
})

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })

function tag(id: string, changes: Partial<Tag> = {}): Tag {
  return { id, public_id: id.padEnd(26, 'a'), status: 'active', created_at: '2026-12-28T08:00:00Z', retired_at: null, retired_reason: null, ...changes }
}
function zone(name: string, changes: Partial<VehicleZone> = {}): VehicleZone {
  return { zone_id: name.toLowerCase(), name, in_use: true, requires_scan: true, ...changes }
}
const vehicle = (unit: string) => ({
  id: unit, unit_number: unit, type_id: 'tractor', site_id: 'north', vin: null, serial_number: 'S', plate: null, meter_unit: 'mi', status: 'active', vehicle_status: 'ok', hold: null, warnings: [],
})

const spare = tag('sparetag', { status: 'unassigned' })

function open(path: string, role: Role, answers: Parameters<typeof fakeServer>[1] = {}) {
  const server = fakeServer(userWith(role), {
    'GET /api/v1/sites': list([{ id: 'north', name: 'North yard', time_zone: 'UTC', status: 'active' }]),
    'GET /api/v1/vehicle-types': list([{ id: 'tractor', name: 'Tractor', inspection_types: ['pre_trip'], rule_set: 'none' }]),
    'GET /api/v1/vehicles': list([vehicle('T-10'), vehicle('T-9'), vehicle('B-1')]),
    'GET /api/v1/vehicle-zones': list([
      { vehicle_id: 'T-10', zones: [zone('Front', { tag: tag('fronttag') }), zone('Rear')] },
      { vehicle_id: 'T-9', zones: [zone('Front', { tag: tag('worntag1', { status: 'damaged' }) }), zone('Cab', { requires_scan: false }), zone('Old', { in_use: false, requires_scan: false, tag: tag('lefttag1') })] },
      { vehicle_id: 'B-1', zones: [] },
    ]),
    'GET /api/v1/tags': list([spare]),
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}

const rows = () => screen.queryAllByRole('rowheader').map((cell) => `${cell.textContent} ${cell.nextElementSibling?.textContent}`)
const sent = (server: ReturnType<typeof open>) => server.fetch.mock.calls
  .filter(([, init]) => init?.method === 'POST').map(([url, init]) => [url, JSON.parse(init!.body as string)])

test('the screen starts with the zones that need a tag that works', async () => {
  open('/tags', 'manager')
  await screen.findByText('Rear')
  expect(rows()).toEqual(['T-9 Front', 'T-10 Rear'])
  expect(screen.getByText('1 vehicle is not listed, because its type has no published inspection template.')).toBeDefined()
  expect(within(screen.getByRole('main')).queryAllByRole('button').map((button) => button.textContent)).toEqual(['Clear filters'])

  await userEvent.selectOptions(screen.getByLabelText('Show'), 'With a tag')
  expect(rows()).toEqual(['T-9 Front', 'T-9 OldNot in a current template', 'T-10 Front'])
  await userEvent.selectOptions(screen.getByLabelText('Show'), 'All zones')
  expect(rows()).toHaveLength(5)
  const search = screen.getByLabelText(/^Search by unit number/)
  for (const code of ['fron ttag', 'fronttag', 'FRON T']) {
    await userEvent.clear(search)
    await userEvent.type(search, code)
    await vi.waitFor(() => expect(rows()).toEqual(['T-10 Front']))
  }
  await userEvent.clear(search)
  await userEvent.type(search, 'zzz')
  await screen.findByText('Nothing matches these filters.')
})

test('says so when nothing is missing, and when there are no zones at all', async () => {
  open('/tags', 'manager', { 'GET /api/v1/vehicle-zones': list([{ vehicle_id: 'T-10', zones: [zone('Front', { tag: tag('fronttag') })] }]) })
  await screen.findByText('No zone that needs a tag is missing one, within these filters.')
})

test('a new tag is made once, even if the server refuses the first try', async () => {
  let tries = 0
  const server = open('/tags', 'admin', {
    'POST /api/v1/tags': () => Response.json({ items: [tag('newtag')] }, { status: 201 }),
    'POST /api/v1/tags/newtag/assign': () => (tries++ ? Response.json(tag('newtag')) : problem(409, 'zone_has_tag')),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Assign a tag to T-10, Rear' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(dialog.getByRole('button', { name: 'Assign a tag' }))
  expect((await dialog.findByRole('alert')).textContent).toContain('This zone has a tag by now.')
  await userEvent.click(dialog.getByRole('button', { name: 'Assign a tag' }))
  await screen.findByText(/^T-10, Rear has a tag now\./)
  const place = { vehicle_id: 'T-10', zone_id: 'rear' }
  expect(sent(server)).toEqual([['/api/v1/tags', { count: 1 }], ['/api/v1/tags/newtag/assign', place], ['/api/v1/tags/newtag/assign', place]])
})

test('replacing a tag needs a reason, and can use a spare one', async () => {
  const server = open('/tags', 'admin', { 'POST /api/v1/tags/worntag1/replace': () => Response.json(spare) })
  await userEvent.click(await screen.findByRole('button', { name: 'Replace the tag of T-9, Front' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.selectOptions(dialog.getByLabelText('New tag for this zone'), await dialog.findByRole('option', { name: 'spar etag' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Replace' }))
  await dialog.findByText('Fill in this field.')
  await userEvent.type(dialog.getByLabelText('Reason'), 'Fell off{Enter}')
  await screen.findByText(/^T-9, Front has a tag now\./)
  expect(sent(server)).toEqual([['/api/v1/tags/worntag1/replace', { new_tag_id: 'sparetag', reason: 'Fell off' }]])
})

test('labels are printed for the active tags that match, whatever is shown', async () => {
  const server = open('/tags', 'admin', { 'POST /api/v1/tag-labels': () => new Response('%PDF-', { headers: { 'Content-Type': 'application/pdf' } }) })
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  await userEvent.click(await screen.findByRole('button', { name: 'Print labels' }))
  const dialog = within(screen.getByRole('dialog'))
  expect(dialog.getByText(/^This makes a PDF with 2 labels\./)).toBeDefined()
  await userEvent.selectOptions(dialog.getByLabelText('Label sheet'), 'wide_2x4in')
  await userEvent.click(dialog.getByRole('button', { name: 'Download PDF' }))
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(click).toHaveBeenCalledOnce()
  expect(sent(server)).toEqual([['/api/v1/tag-labels', { size: 'wide_2x4in', tag_ids: ['lefttag1', 'fronttag'] }]])
})

test('a refused PDF says why', async () => {
  open('/tags/spare', 'admin', { 'POST /api/v1/tag-labels': () => problem(409, 'tag_unusable') })
  await userEvent.click(await screen.findByRole('button', { name: 'Print labels' }))
  await userEvent.click(screen.getByRole('button', { name: 'Download PDF' }))
  expect((await screen.findByRole('alert')).textContent).toContain('This tag is damaged or retired.')
})

test('the tags of a retired vehicle can be retired, but not printed or replaced', async () => {
  open('/tags?show=tagged', 'admin', {
    'GET /api/v1/vehicles': list([{ ...vehicle('T-1'), status: 'retired' }]),
    'GET /api/v1/vehicle-zones': list([{ vehicle_id: 'T-1', zones: [zone('Front', { in_use: false, requires_scan: false, tag: tag('fronttag') })] }]),
  })
  await screen.findByText('The vehicle is retired')
  expect(screen.getByRole('button', { name: 'Retire the tag of T-1, Front' })).toBeDefined()
  expect(screen.queryByRole('button', { name: /^Replace/ })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Print labels' }))
  await screen.findByText('There are no tags to print.')
})

test('a short search does not find tags by chance', async () => {
  open('/tags?show=all&q=ro', 'manager') // in "fronttag", but also in Front
  await screen.findAllByText('Front')
  const search = screen.getByLabelText(/^Search by unit number/)
  await userEvent.clear(search)
  await userEvent.type(search, 'tt') // only in "fronttag"
  await screen.findByText('Nothing matches these filters.')
})

test('a filter for a batch that is used up shows every spare tag', async () => {
  open('/tags/spare?batch=2026-01-01T00:00:00Z', 'admin')
  await screen.findByText('spar etag')
})

test('a slow save does not close a dialog that was opened later', async () => {
  let answer = () => {}
  open('/tags', 'admin', { 'POST /api/v1/tags/worntag1/retire': () => new Promise((resolve) => { answer = () => resolve(Response.json(spare)) }) })
  await userEvent.click(await screen.findByRole('button', { name: 'Retire the tag of T-9, Front' }))
  await userEvent.type(screen.getByLabelText('Reason'), 'Lost{Enter}')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await userEvent.click(screen.getByRole('button', { name: 'Assign a tag to T-10, Rear' }))
  answer()
  await screen.findByText('The tag is retired.')
  expect(screen.getByRole('dialog', { name: 'Assign a tag to T-10, Rear' })).toBeDefined()
})

test('one batch of spare tags can be printed', async () => {
  open('/tags/spare', 'admin', { 'GET /api/v1/tags': list([spare, tag('later1', { created_at: '2026-12-29T08:00:00Z' }), tag('later2', { created_at: '2026-12-29T08:00:00Z' })]) })
  await userEvent.selectOptions(await screen.findByLabelText('Created'), await screen.findByRole('option', { name: /, 2 tags$/ }))
  await userEvent.click(screen.getByRole('button', { name: 'Print labels' }))
  await screen.findByText(/^This makes a PDF with 2 labels\./)
})

test('spare tags are created in batches and can be retired', async () => {
  const server = open('/tags/spare', 'admin', {
    'POST /api/v1/tags': () => Response.json({ items: [spare, tag('b')] }, { status: 201 }),
    'POST /api/v1/tags/sparetag/retire': () => Response.json(spare),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Create tags' }))
  const count = screen.getByLabelText('How many')
  await userEvent.clear(count)
  await userEvent.type(count, '201{Enter}')
  await screen.findByText('Enter a number from 1 to 200.')
  await userEvent.clear(count)
  await userEvent.type(count, '2{Enter}')
  await screen.findByText('2 tags are created.')
  await userEvent.click(screen.getByRole('button', { name: 'Retire tag spar etag' }))
  await userEvent.type(screen.getByLabelText('Reason'), 'Misprint{Enter}')
  await screen.findByText('The tag is retired.')
  expect(sent(server)).toEqual([['/api/v1/tags', { count: 2 }], ['/api/v1/tags/sparetag/retire', { reason: 'Misprint' }]])
})
