// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { Role, TagRepairTask } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, userWith } from '../../test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString()

function task(id: string, changes: Partial<TagRepairTask>): TagRepairTask {
  return {
    id, vehicle_id: 'T-9', zone_id: 'front', zone_name: 'Front', report_count: 1, first_reported_at: hoursAgo(1), last_reported_at: hoursAgo(1),
    last_reason: 'tag_missing', last_inspection_id: 'i1', photo_ids: [], ...changes,
  }
}
const vehicle = (unit: string, site: string) => ({
  id: unit, unit_number: unit, type_id: 'tractor', site_id: site, vin: null, serial_number: 'S', plate: null, meter_unit: 'mi', status: 'active', vehicle_status: 'ok', hold: null, warnings: [],
})
const site = (id: string) => ({ id, name: `${id} yard`, time_zone: 'UTC', status: 'active' })
const zone = (id: string, changes = {}) => ({ zone_id: id, name: id, in_use: true, requires_scan: true, ...changes })
const tag = { id: 'oldtag', public_id: 'oldtag'.padEnd(26, 'a'), status: 'active', created_at: hoursAgo(99), retired_at: null, retired_reason: null }

function open(path: string, role: Role) {
  let tasks = [
    task('new', {}),
    task('old', { vehicle_id: 'T-10', zone_id: 'rear', zone_name: 'Rear', report_count: 5, first_reported_at: hoursAgo(75), last_reason: 'tag_unreadable', last_inspection_id: 'i2', photo_ids: ['p1'] }),
    task('gone', { zone_id: 'step', zone_name: 'Step', first_reported_at: hoursAgo(25) }),
  ]
  const drop = (id: string) => { tasks = tasks.filter((one) => one.id !== id) }
  const server = fakeServer(userWith(role), {
    'GET /api/v1/sites': list([site('North'), site('South')]),
    'GET /api/v1/vehicles': list([vehicle('T-10', 'North'), vehicle('T-9', 'South'), vehicle('T-8', 'South')]),
    'GET /api/v1/vehicle-zones': list([
      { vehicle_id: 'T-10', zones: [zone('rear', { tag })] },
      { vehicle_id: 'T-9', zones: [zone('front'), zone('step', { in_use: false, tag })] },
    ]),
    'GET /api/v1/tags': list([]),
    'GET /api/v1/tag-repair-tasks': () => list(tasks)(),
    'POST /api/v1/tag-repair-tasks/new/close': () => { drop('new'); return new Response(null, { status: 204 }) },
    'POST /api/v1/tags': () => Response.json({ items: [{ ...tag, id: 'newtag' }] }, { status: 201 }),
    'POST /api/v1/tags/oldtag/replace': () => { drop('old'); return Response.json(tag) },
    'GET /api/v1/unverified-zones': list([
      { vehicle_id: 'T-8', zone_count: 10, unverified_count: 0 },
      { vehicle_id: 'T-9', zone_count: 8, unverified_count: 1 },
      { vehicle_id: 'T-10', zone_count: 3, unverified_count: 2 },
    ]),
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}

const cells = () => screen.getAllByRole('row').slice(1).map((row) => [...row.children].map((cell) => cell.textContent))
const sent = (server: ReturnType<typeof open>) => server.fetch.mock.calls
  .filter(([, init]) => init?.method === 'POST').map(([url, init]) => [url, JSON.parse(init!.body as string)])

test('open tasks show the zone, photo, age and number of reports, the oldest first', async () => {
  open('/tags/problems', 'admin')
  await screen.findByRole('link', { name: 'To repair (3)' })
  await screen.findByText('Rear')
  expect(cells().map((row) => [row[0], row[1], row[3], row[4].replace(/ago.*/, 'ago'), row[5], row[6]])).toEqual([
    ['T-10', 'Rear', 'Tag unreadableOpen the inspection', '3 days ago', '5', 'ReplaceClose'],
    ['T-9', 'Step', 'Tag missingOpen the inspection', '1 day ago', '1', 'Close'], // no template has this zone now
    ['T-9', 'Front', 'Tag missingOpen the inspection', 'Less than a day ago', '1', 'Assign a tagClose'],
  ])
  expect(screen.getByRole('img', { name: 'Photo of the tag of T-10, Rear, 1 of 1' }).getAttribute('src')).toBe('/api/v1/photos/p1')
  expect(screen.getAllByText('No photo')).toHaveLength(2)
  expect(screen.getByRole('link', { name: 'Open the inspection with the latest report on T-10, Rear' }).getAttribute('href')).toBe('/inspections/i2')
  await userEvent.selectOptions(screen.getByLabelText('Site'), 'North yard')
  expect(cells()).toHaveLength(1)
})

test('a replaced tag leaves the list', async () => {
  const server = open('/tags/problems', 'admin')
  await userEvent.click(await screen.findByRole('button', { name: 'Replace the tag of T-10, Rear' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.type(dialog.getByLabelText('Reason'), 'Cracked')
  await userEvent.click(dialog.getByRole('button', { name: 'Replace' }))
  await screen.findByRole('link', { name: 'To repair (2)' })
  expect(sent(server)).toEqual([['/api/v1/tags', { count: 1 }], ['/api/v1/tags/oldtag/replace', { new_tag_id: 'newtag', reason: 'Cracked' }]])
})

test('a manager closes a task with a reason, but does not change tags', async () => {
  const server = open('/tags/problems', 'manager')
  await userEvent.click(await screen.findByRole('button', { name: 'Close the task for T-9, Front' }))
  expect(screen.queryByRole('button', { name: /^(Replace|Assign)/ })).toBeNull()
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(dialog.getAllByRole('button', { name: 'Close' }).at(-1)!)
  await dialog.findByText('Fill in this field.')
  await userEvent.type(dialog.getByLabelText('Reason'), 'It works{Enter}')
  await screen.findByText('The task for T-9, Front is closed.')
  await vi.waitFor(() => expect(cells()).toHaveLength(2))
  expect(sent(server)).toEqual([['/api/v1/tag-repair-tasks/new/close', { reason: 'It works' }]])
})

test('the share of unverified zones is by vehicle, the largest first', async () => {
  open('/tags/problems', 'manager')
  await userEvent.click(await screen.findByRole('link', { name: 'Unverified zones' }))
  await screen.findByRole('columnheader', { name: 'Share' })
  expect(cells()).toEqual([
    ['T-10', 'North yard', '3', '2', '67%'],
    ['T-9', 'South yard', '8', '1', '13%'],
    ['T-8', 'South yard', '10', '0', '0%'],
  ])
})

test('mechanics cannot open it', async () => {
  const server = open('/tags/problems', 'mechanic')
  await screen.findByRole('button', { name: 'Sign out' })
  expect(server.fetch.mock.calls.some(([url]) => url.includes('tag-repair'))).toBe(false)
})
