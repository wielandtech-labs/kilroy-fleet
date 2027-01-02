// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'
import { AuditAction, AuditActorKind, AuditRecordKind, type AuditEntry } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, userWith } from '../../test/server.ts'
import en from '../../text/en.json'
import { details, type Lookups } from './details.ts'

const lookups = {
  people: [{ id: 'p1', name: 'Dana Reyes', active: true }, { id: 'p2', name: 'Sam Ortiz', active: true }],
  vehicles: [{ id: 'v1', unit_number: 'T-104', status: 'active' }],
  sites: [{ id: 's1', name: 'North', status: 'active' }],
  types: [{ id: 't1', name: 'Tractor' }],
  zones: [{ vehicle_id: 'v1', zones: [{ zone_id: 'z1', name: 'Front' }] }],
} as unknown as Lookups

function entry(action: AuditAction, more: Partial<AuditEntry> = {}): AuditEntry {
  return { id: `e-${action}`, at: '2026-12-28T12:00:00Z', actor_kind: 'user', actor_id: 'p1', action, record_kind: 'user', record_id: 'p2', ...more }
}
const lines = (action: AuditAction, more: Partial<AuditEntry>) => details(entry(action, more), lookups).map(({ label, text }) => `${label}: ${text}`)

test('every action, actor and kind of record has a text', () => {
  const inTexts = Object.entries(en.audit.action).flatMap(([kind, verbs]) => Object.keys(verbs).map((verb) => `${kind}.${verb}`))
  expect(inTexts.sort()).toEqual(Object.values(AuditAction).sort())
  expect(Object.keys(en.audit.kind).sort()).toEqual(Object.values(AuditRecordKind).sort())
  expect(Object.keys(en.audit.actor).sort()).toEqual(Object.values(AuditActorKind).filter((kind) => kind !== 'user').sort())
  // Two actions with one text could not be told apart in the filter.
  const texts = Object.values(en.audit.action).flatMap((verbs) => Object.values(verbs))
  expect(new Set(texts).size).toBe(texts.length)
})

test('a change says what was different before, and leaves out the rest', () => {
  const user = { name: 'Sam Ortiz', email: 'sam@example.com', active: true, roles: ['driver'], permissions: [] }
  expect(lines('user.updated', { before: user, after: { ...user, roles: ['driver', 'manager'], permissions: ['certify_repairs'] } }))
    .toEqual(['Roles: from Driver to Driver, Manager', 'Can certify repairs: from No to Yes'])
  expect(lines('user.created', { after: user }))
    .toEqual(['Name: Sam Ortiz', 'Email address: sam@example.com', 'Account: Active', 'Roles: Driver'])

  const defect = { revision: 1, status: 'open', severity: 'safety' }
  expect(lines('defect.severity_changed', { record_kind: 'defect', before: defect, after: { ...defect, revision: 2, severity: 'minor', reason: 'Only a drip' } }))
    .toEqual(['Severity: from Safety-critical to Minor', 'Reason: Only a drip'])
  expect(lines('defect.assigned', { record_kind: 'defect', before: { ...defect, assignee_id: 'p2' }, after: defect }))
    .toEqual(['Assigned to: from Sam Ortiz to nothing'])
  expect(lines('vehicle.hold_released', { before: { hold_id: 'h1', reason: 'Brakes' }, after: { hold_id: 'h1', reason: 'Tested' } }))
    .toEqual(['Reason: Tested'])
})

test('records without a simple form are put into words too', () => {
  const schedule = { weekdays: ['monday', 'friday'], inspections: [{ inspection_type: 'pre_trip', deadline: '08:00', grace_minutes: 60 }] }
  expect(lines('schedule.deleted', { record_kind: 'schedule', vehicle_id: 'v1', before: { vehicle_id: 'v1', ...schedule } }))
    .toEqual(['Days of the week: Monday, Friday', 'Inspections: Pre-trip by 08:00, and 60 more minutes'])
  expect(lines('user.alerts_changed', { before: { sites: [] }, after: { sites: [{ site_id: 's1', alerts: ['hold'] }] } }))
    .toEqual(['Email alerts: from nothing to North: Holds'])
  const counts = { inspections: 1284, defects: 1, report_reviews: 0, expected_inspections: 2, photos: 3 }
  const removed = 'inspections: 1,284, defects: 1, reviews: 0, expected inspections: 2, photos: 3'
  expect(lines('vehicle.records_removed', { record_kind: 'vehicle', after: { keep_months: 12, ...counts } }))
    .toEqual(['Keep records: 12 months', `Removed: ${removed}`])
  expect(lines('retention.changed', { record_kind: 'org', before: { keep_months: null }, after: { keep_months: 12, confirmed: counts } }))
    .toEqual(['Keep records: from no limit to 12 months', `Confirmed for removal: ${removed}`])
  expect(lines('inspection.verdicts_recomputed', {
    record_kind: 'inspection', before: [{ scan_id: 'x', verdict: 'pending' }], after: [{ scan_id: 'x', verdict: 'strong' }],
  })).toEqual(['Verdict of a scan: from Pending to Strong'])
  expect(lines('tag.assigned', { record_kind: 'tag', vehicle_id: 'v1', before: { status: 'unassigned' }, after: { status: 'active', vehicle_id: 'v1', zone_id: 'z1' } }))
    .toEqual(['Status: from Unassigned to Active', 'Zone: Front'])
  expect(lines('phone.forgotten', {
    record_kind: 'phone',
    before: { name: 'Yard phone', held_reports: [{ id: 'r1', driver_id: 'p2', unit_number: 'T-104', signed_at: '2026-12-28T12:00:00Z' }] },
  })).toEqual(['Name: Yard phone', expect.stringMatching(/^Work that it said it still holds: T-104, signed by Sam Ortiz on Dec 28, 2026/)])
  expect(lines('expected_inspection.excuse_undone', {
    record_kind: 'expected_inspection',
    before: { vehicle_id: 'v1', day: '2026-12-28', inspection_type: 'pre_trip', status: 'excused' },
    after: { vehicle_id: 'v1', day: '2026-12-28', inspection_type: 'pre_trip', status: 'missed' },
    vehicle_id: 'v1',
  })).toEqual(['Day: Dec 28, 2026', 'Inspection: Pre-trip', 'Status: from Excused to Missed'])
})

test('a field that the page does not know is named without its value', () => {
  expect(lines('user.updated', { after: { surprise: 'hunter2' } })).toEqual(['This page cannot show: surprise'])
})

test('an admin narrows the log down, and the server does the filtering', async () => {
  const asked: URLSearchParams[] = []
  const all = (items: unknown[]) => () => Response.json({ items, next_cursor: null })
  fakeServer(userWith('admin'), {
    'GET /api/v1/people': all(lookups.people),
    'GET /api/v1/vehicles': all(lookups.vehicles),
    'GET /api/v1/sites': all(lookups.sites),
    'GET /api/v1/vehicle-types': all(lookups.types),
    'GET /api/v1/vehicle-zones': all(lookups.zones),
    'GET /api/v1/audit-log': (url) => {
      asked.push(new URL(url, 'http://localhost').searchParams)
      return all([
        entry('defect.severity_changed', { record_kind: 'defect', record_id: 'd1', vehicle_id: 'v1' }),
        entry('backup.created', { record_kind: 'org', record_id: 'o1', actor_kind: 'command_line', actor_id: undefined }),
      ])()
    },
  })
  window.history.pushState(null, '', '/audit-log?from=2026-12-27&to=2026-12-28')
  render(<App />)
  const row = within(await screen.findByRole('row', { name: /Changed the severity of a defect/ }))
  row.getByText('Dana Reyes')
  expect(row.getByRole('link', { name: 'Defect, T-104' }).getAttribute('href')).toBe('/defects/d1')
  screen.getByRole('row', { name: /Command on the server/ })
  // Both days as a whole, in the time zone of the browser.
  expect(asked.at(-1)!.get('from')).toBe(new Date(2026, 11, 27).toISOString())
  expect(asked.at(-1)!.get('until')).toBe(new Date(2026, 11, 29).toISOString())

  await userEvent.selectOptions(screen.getByLabelText('Who'), 'The server itself')
  await userEvent.selectOptions(screen.getByLabelText('What they did'), 'Removed old records')
  await expect.poll(() => asked.at(-1)!.get('action')).toBe('vehicle.records_removed')
  expect(asked.at(-1)!.get('actor_kind')).toBe('system')
  expect(asked.at(-1)!.get('actor_id')).toBeNull()

  await userEvent.click(screen.getByRole('link', { name: 'Show only this: Defect, T-104' }))
  await expect.poll(() => asked.at(-1)!.toString()).toBe('record_id=d1')
  expect((screen.getByLabelText('Record') as HTMLSelectElement).selectedOptions[0].text).toBe('The one you chose')
})
