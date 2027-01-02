// SPDX-License-Identifier: AGPL-3.0-or-later
import { focusManager } from '@tanstack/react-query'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import type { Role, Today } from '../api/client.gen.ts'
import App from '../App.tsx'
import en from '../text/en.json'
import { fakeServer, problem, userWith } from '../test/server.ts'

const none: Today = {
  as_of: '2026-12-28T15:00:00Z', from_day: '2026-12-28', to_day: '2026-12-28',
  missed_inspections: 0, late_inspections: 0, do_not_operate_vehicles: 0, safety_defects: 0, unverified_inspections: 0, rejected_inspections: 0, phones_needing_attention: 0,
}
const some: Today = {
  ...none, missed_inspections: 12, late_inspections: 0, do_not_operate_vehicles: 3, safety_defects: 4, unverified_inspections: 5, rejected_inspections: 1, phones_needing_attention: 2,
}

function open(path: string, answer: () => Response, role: Role = 'manager') {
  const server = fakeServer(userWith(role), {
    'GET /api/v1/sites': () => Response.json({ items: [{ id: 'north', name: 'North yard', time_zone: 'UTC', status: 'active' }], next_cursor: null }),
    'GET /api/v1/today': answer,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return () => server.fetch.mock.calls.map(([url]) => url).filter((url) => url.startsWith('/api/v1/today'))
}

const links = () => within(screen.getByRole('main')).getAllByRole('link').map((link) => [link.textContent, link.getAttribute('href')])

afterEach(() => {
  focusManager.setFocused(undefined)
  vi.useRealTimers()
})

test('each number links to its list, in order of urgency', async () => {
  open('/', () => Response.json(some))
  await screen.findByText('12')
  const day = 'from=2026-12-28&to=2026-12-28'
  expect(links()).toEqual([
    ['12 Missed inspections', `/inspections?${day}&result=missed`],
    ['0 Late inspections', `/inspections?${day}&timing=late`],
    ['3 Vehicles marked “Do not operate”', '/vehicles?condition=do_not_operate'],
    ['4 Safety-critical defects not resolved yet', '/defects?severity=safety'],
    ['5 Inspections with an unverified zone', `/inspections?${day}&verification=unverified`],
    ['1 Inspections with a rejected zone', `/inspections?${day}&verification=rejected`],
    ['2 Phones with work that is stuck', '/phones?show=attention'],
  ])
  screen.getByText(/^Monday, December 28, 2026 · Updated Dec 28, 2026/)
})

test('a site limits the numbers and the lists they open', async () => {
  const asked = open('/', () => Response.json({ ...some, from_day: '2026-12-27' }))
  await screen.findByText(/^Sunday, December 27, 2026 to Monday, December 28, 2026, because it is not the same day at every site/)
  await screen.findByRole('option', { name: 'North yard' })
  await userEvent.selectOptions(screen.getByLabelText('Vehicle’s site'), 'North yard')
  await screen.findByText('12')
  expect(asked()).toEqual(['/api/v1/today', '/api/v1/today?site_id=north'])
  expect(window.location.search).toBe('?site=north')
  // Phones belong to no site.
  for (const [, href] of links().slice(0, -1)) expect(href).toContain('?site=north&')
  expect(links()[0][1]).toBe('/inspections?site=north&from=2026-12-27&to=2026-12-28&result=missed')
})

test('a day without problems does not claim that anything is safe', async () => {
  open('/', () => Response.json(none))
  await screen.findByText(en.today.empty)
  screen.getByText(/says nothing about the condition of a vehicle/)
  screen.getByText(/Updated Dec 28, 2026/)
})

test('it refreshes every minute while the page is visible', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  let answer = () => Response.json(some)
  const asked = open('/', () => answer())
  await screen.findByText('12')
  answer = () => Response.json({ ...some, missed_inspections: 13, as_of: '2026-12-28T15:01:00Z' })
  await act(() => vi.advanceTimersByTimeAsync(61_000))
  await screen.findByText('13')
  expect(asked()).toHaveLength(2)

  act(() => focusManager.setFocused(false))
  await act(() => vi.advanceTimersByTimeAsync(300_000))
  expect(asked()).toHaveLength(2)
  act(() => focusManager.setFocused(true)) // it does not wait for the next minute
  await vi.waitFor(() => expect(asked()).toHaveLength(3))

  // If it fails, the last numbers stay, with a warning.
  answer = () => problem(400, 'bad_request')
  await act(() => vi.advanceTimersByTimeAsync(61_000))
  expect((await screen.findByRole('alert')).textContent).toMatch(/^These numbers may be out of date\./)
  screen.getByText('13')
  answer = () => Response.json(none)
  await act(() => vi.advanceTimersByTimeAsync(61_000))
  await screen.findByText(en.today.empty)
  expect(screen.queryByRole('alert')).toBeNull()
})

test('numbers that cannot be read can be tried again', async () => {
  let broken = true
  open('/', () => (broken ? problem(403, 'forbidden') : Response.json(some)))
  await screen.findByRole('alert')
  broken = false
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByText('12')
})

test('mechanics do not get the numbers', async () => {
  const asked = open('/', () => problem(403, 'forbidden'), 'mechanic')
  await screen.findByRole('heading', { level: 1, name: 'Welcome, Dana Reyes' })
  expect(asked()).toEqual([])
})
