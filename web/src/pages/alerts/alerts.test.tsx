// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test } from 'vitest'
import type { SiteAlerts, User } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const sites = [
  { id: 'south', name: 'South', time_zone: 'UTC', status: 'active' },
  { id: 'north', name: 'North', time_zone: 'UTC', status: 'active' },
  { id: 'old', name: 'Old yard', time_zone: 'UTC', status: 'retired' },
]

function open(path: string, user: User, { stored = [], email = true, answers = {} }: { stored?: SiteAlerts[]; email?: boolean; answers?: Parameters<typeof fakeServer>[1] } = {}) {
  const saved = { sites: stored }
  const sam: User = { id: 'sam', name: 'Sam Ortiz', email: 'sam@example.com', roles: ['mechanic'], permissions: [], active: true }
  const lee: User = { ...sam, id: 'lee', name: 'Lee Park', roles: ['driver'] }
  const read = () => Response.json({ ...saved, email_configured: email })
  const server = fakeServer(user, {
    'GET /api/v1/sites': () => Response.json({ items: sites, next_cursor: null }),
    'GET /api/v1/users': () => Response.json({ items: [user, sam, lee], next_cursor: null }),
    'GET /api/v1/devices': () => Response.json({ items: [], next_cursor: null }),
    ...Object.fromEntries([user.id, 'sam'].flatMap((id) => [
      [`GET /api/v1/users/${id}/alerts`, read],
      [`PUT /api/v1/users/${id}/alerts`, (_: string, init?: RequestInit) => {
        saved.sites = JSON.parse(init!.body as string).sites
        return read()
      }],
    ])),
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return { server, saved }
}

const box = (name: string) => screen.getByRole<HTMLInputElement>('checkbox', { name })

test('a manager chooses emails for each site', async () => {
  const { saved } = open('/alerts', userWith('manager'), { stored: [{ site_id: 'south', alerts: ['hold'] }] })
  await screen.findByRole('checkbox', { name: 'Holds at South' })
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['North', 'South'])
  expect(screen.getAllByRole('checkbox').filter((input) => (input as HTMLInputElement).checked)).toEqual([box('Holds at South')])
  expect(screen.queryByText(/cannot send emails yet/)).toBeNull()

  await userEvent.click(box('Missed inspections at North'))
  await userEvent.click(box('Safety-critical defects at North'))
  await userEvent.click(box('Holds at South'))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('The email alerts are saved.')
  expect(saved.sites).toEqual([{ site_id: 'north', alerts: ['missed_inspection', 'safety_defect'] }, { site_id: 'south', alerts: [] }])
  expect(box('Missed inspections at North').checked).toBe(true)
})

test('unsaved choices are not lost without a question, or when saving fails', async () => {
  open('/alerts', userWith('manager'), { answers: { 'PUT /api/v1/users/user-manager/alerts': () => problem(500, 'internal') } })
  await userEvent.click(await screen.findByRole('checkbox', { name: 'Holds at North' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Something went wrong. Try again.')
  expect(box('Holds at North').checked).toBe(true)
  await userEvent.click(screen.getByRole('link', { name: 'Home' }))
  await screen.findByRole('dialog')
  expect(box('Holds at North').checked).toBe(true)
})

test('a mechanic cannot choose missed inspections, and an old choice of them does not stop saving', async () => {
  const { saved } = open('/alerts', userWith('mechanic'), {
    email: false, stored: [{ site_id: 'north', alerts: ['missed_inspection', 'hold'] }, { site_id: 'old', alerts: ['hold'] }],
  })
  await screen.findByText(/cannot send emails yet/)
  expect(screen.queryByRole('columnheader', { name: 'Missed inspections' })).toBeNull()
  await userEvent.click(box('Holds at Old yard (retired)'))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('The email alerts are saved.')
  expect(saved.sites).toEqual([{ site_id: 'north', alerts: ['hold'] }, { site_id: 'old', alerts: [] }])
})

test('an admin chooses for someone else, but not for a driver', async () => {
  const { saved } = open('/users/sam', userWith('admin'))
  await userEvent.click(await screen.findByRole('checkbox', { name: 'Safety-critical defects at North' }))
  expect(screen.queryByRole('checkbox', { name: 'Missed inspections at North' })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('The email alerts are saved.')
  expect(saved.sites).toEqual([{ site_id: 'north', alerts: ['safety_defect'] }])
  await userEvent.click(screen.getByRole('link', { name: 'Users' }))
  await userEvent.click(await screen.findByRole('link', { name: 'Lee Park' }))
  await screen.findByRole('heading', { level: 1, name: 'Lee Park' })
  expect(screen.queryByRole('heading', { name: 'Email alerts' })).toBeNull()
})

test('someone who only certifies repairs has no email alerts', async () => {
  open('/alerts', { ...userWith('driver'), permissions: ['certify_repairs'] })
  await screen.findByRole('heading', { level: 1, name: 'You cannot open this page' })
  expect(screen.queryByRole('link', { name: 'Email alerts' })).toBeNull()
})
