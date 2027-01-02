// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test } from 'vitest'
import type { CrashReport, HeldReport, Phone, Role } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, userWith } from '../../test/server.ts'
import en from '../../text/en.json'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const held = (id: string, more: Partial<HeldReport> = {}): HeldReport => ({
  id, kind: 'inspection', driver_id: 'sam', unit_number: 'T-104', signed_at: '2026-12-28T12:00:00Z', needs_attention: false, ...more,
})
const phone = (name: string, more: Partial<Phone> = {}): Phone => ({
  id: name, name, app_version: '1.4.0', platform: 'android 36', reported_by: 'sam', reported_at: '2026-12-28T15:00:00Z', held: [], ...more,
})
const phones = [
  phone('Empty phone', { reported_at: '2026-12-28T16:00:00Z' }),
  phone('Waiting phone', { held: [held('1', { kind: 'review', unit_number: 'T-7' })] }),
  phone('Stuck phone', {
    held: [held('2', { needs_attention: true, refusal: 'inspection_differs' }), held('3', { needs_attention: true }), held('4', { refusal: 'brand_new', needs_attention: true })],
  }),
]

const all = (items: unknown[]) => () => Response.json({ items, next_cursor: null })
function open(path: string, role: Role, found: Phone[] = phones) {
  let left = found
  const server = fakeServer(userWith(role), {
    'GET /api/v1/people': all([{ id: 'sam', name: 'Sam Ortiz', active: true }]),
    'GET /api/v1/phones': () => all(left)(),
    'DELETE /api/v1/phones/Stuck phone': () => {
      left = left.filter(({ name }) => name !== 'Stuck phone')
      return new Response(null, { status: 204 })
    },
    'GET /api/v1/crash-reports': all(crashes),
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}
const names = async () => (await screen.findAllByRole('rowheader')).map((cell) => cell.textContent)

test('phones with stuck work come first, and say what is wrong with it', async () => {
  open('/phones', 'manager')
  expect(await names()).toEqual(['Stuck phone', 'Empty phone', 'Waiting phone'])
  const stuck = within(screen.getByRole('row', { name: /Stuck phone/ }))
  const items = stuck.getAllByRole('listitem').map((item) => item.textContent)
  expect(items[0]).toMatch(/^Inspection of T-104 RefusedSigned by Sam Ortiz, Dec 28, 2026.*The server already has another version of it\.$/)
  expect(items[1]).toMatch(/Waiting for more than a day/)
  expect(items[2]).toMatch(/Reason code: brand_new$/)
  expect(screen.getByRole('row', { name: /Waiting phone/ }).textContent).toMatch(/Review of the last report of T-7 WaitingSigned/)
  expect(screen.getByRole('row', { name: /Empty phone/ }).textContent).toContain('Nothing')
  // Only admins can take one off the list.
  expect(screen.queryByRole('button', { name: /^Take off the list/ })).toBeNull()
})

test('the list narrows down to the phones that Today counts, and by vehicle', async () => {
  open('/phones?show=attention', 'manager')
  expect(await names()).toEqual(['Stuck phone'])
  await userEvent.selectOptions(screen.getByLabelText('Show'), en.phones.show_holding)
  expect(await names()).toEqual(['Stuck phone', 'Waiting phone'])
  await userEvent.type(screen.getByLabelText(en.phones.search), 't-7')
  await waitFor(async () => expect(await names()).toEqual(['Waiting phone']))
})

test('an admin takes a lost phone off the list, and is told what it still holds', async () => {
  open('/phones', 'admin')
  await userEvent.click(await screen.findByRole('button', { name: 'Take off the list: Stuck phone' }))
  const dialog = within(screen.getByRole('dialog'))
  dialog.getByText(/^3 signed reports never reached the server from this phone\./)
  await userEvent.click(dialog.getByRole('button', { name: 'Take off the list' }))
  await screen.findByText(en.phones.forgotten)
  expect(await names()).toEqual(['Empty phone', 'Waiting phone'])
})

test('many reports of one phone are folded', async () => {
  open('/phones', 'manager', [phone('Full phone', { held: [1, 2, 3, 4].map((n) => held(String(n))) })])
  expect((await screen.findByText('4 reports')).tagName).toBe('SUMMARY')
})

test('without phones, the page says when one appears', async () => {
  open('/phones', 'manager', [])
  await screen.findByText(en.phones.empty)
})

const crashes: CrashReport[] = [
  {
    id: 'c1', source: 'app', version: '1.4.0', platform: 'android 36', screen: '/zone', message: 'TypeError: <b>x</b> is undefined', stack: 'at Zone (index.js:1:2)',
    happened_at: '2026-12-28T12:00:00Z', received_at: '2026-12-28T12:01:00Z', user_id: 'sam', phone_name: 'Yard phone',
  },
  {
    id: 'c2', source: 'dashboard', version: '1.5.0', platform: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36',
    screen: '/tags', message: 'Error: a bug', stack: '', happened_at: '2026-12-28T11:00:00Z', received_at: '2026-12-28T11:00:00Z', user_id: 'gone',
  },
]

test('an admin reads what broke, where and on which device', async () => {
  open('/crash-reports', 'admin')
  const [, app, dashboard] = await screen.findAllByRole('row')
  for (const text of ['TypeError: <b>x</b> is undefined', 'at Zone (index.js:1:2)', 'Driver app 1.4.0', '/zone', 'Yard phone', 'android 36']) within(app).getByText(text)
  await within(app).findByText('Sam Ortiz')
  expect(dashboard.textContent).toMatch(/Dashboard 1\.5\.0.*Chrome on Linux/)
  expect(within(dashboard).queryByText(en.crash_reports.stack)).toBeNull()
})

test('a manager cannot open the crash reports', async () => {
  const server = open('/crash-reports', 'manager')
  await screen.findByRole('heading', { level: 1, name: 'You cannot open this page' })
  expect(server.fetch.mock.calls.some(([url]) => url.startsWith('/api/v1/crash-reports'))).toBe(false)
})
