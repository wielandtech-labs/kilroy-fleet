// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test } from 'vitest'
import type { LegalHold, RemovalCounts } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const none: RemovalCounts = { inspections: 0, defects: 0, report_reviews: 0, expected_inspections: 0, photos: 0 }
const some: RemovalCounts = { inspections: 1284, defects: 97, report_reviews: 3, expected_inspections: 40, photos: 21 }
const hold: LegalHold = {
  id: 'h1', vehicle_id: 'v1', from_day: null, to_day: '2026-03-31', reason: 'Accident claim', placed_by: 'p1', placed_at: '2026-04-01T12:00:00Z',
  released_by: null, released_at: null, release_reason: null,
}

function open(keepMonths: number | null, { answers = {}, holds = [] }: { answers?: Parameters<typeof fakeServer>[1]; holds?: LegalHold[] } = {}) {
  const saved: unknown[] = []
  const placed: unknown[] = []
  const read = (init?: RequestInit) => JSON.parse(init!.body as string)
  const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })
  const server = fakeServer(userWith('admin'), {
    'GET /api/v1/retention': () => Response.json({ keep_months: keepMonths, next_removal: none, restored_backup_at: null }),
    'GET /api/v1/retention/preview': () => Response.json(some),
    'PUT /api/v1/retention': (_, init) => {
      saved.push(read(init))
      keepMonths = read(init).keep_months
      return Response.json({ keep_months: keepMonths, next_removal: none, restored_backup_at: null })
    },
    'GET /api/v1/legal-holds': () => list(holds)(),
    'POST /api/v1/legal-holds': (_, init) => {
      placed.push(read(init))
      return Response.json(hold, { status: 201 })
    },
    'POST /api/v1/legal-holds/h1/release': (_, init) => {
      holds = [{ ...hold, released_by: 'p1', released_at: '2026-05-01T12:00:00Z', release_reason: read(init).reason }]
      return Response.json(holds[0])
    },
    'GET /api/v1/vehicles': list([{ id: 'v1', unit_number: 'T-104', status: 'active' }, { id: 'v2', unit_number: 'T-9', status: 'retired' }]),
    'GET /api/v1/users/names': list([{ id: 'p1', name: 'Dana Reyes' }]),
    ...answers,
  })
  window.history.pushState(null, '', '/retention')
  render(<App />)
  return { server, saved, placed }
}

const dialog = () => within(screen.getByRole('dialog'))
const save = () => userEvent.click(screen.getByRole('button', { name: 'Save' }))

async function choose(months: string) {
  await userEvent.click(await screen.findByLabelText('Remove records after a number of months'))
  await userEvent.clear(screen.getByLabelText('Months'))
  await userEvent.type(screen.getByLabelText('Months'), months)
  await save()
}

test('a shorter time is saved only after a dialog that says how many records go', async () => {
  const { saved } = open(null)
  await choose('12')
  await dialog().findByText('1,284')
  expect(dialog().getByText(/^Records will be kept for 12 months\./)).toBeDefined()
  expect(saved).toEqual([])
  await userEvent.click(dialog().getByRole('button', { name: 'Cancel' }))
  expect(saved).toEqual([])

  await save()
  await userEvent.click(await dialog().findByRole('button', { name: 'Remove these records' }))
  await screen.findByText('The retention setting is saved.')
  expect(saved).toEqual([{ keep_months: 12, confirmed: some }])
  expect(screen.queryByRole('dialog')).toBeNull()
})

test('a longer time and keeping everything need no confirmation', async () => {
  const { saved } = open(12)
  await choose('24')
  await waitFor(() => expect(saved).toEqual([{ keep_months: 24 }]))
  await userEvent.click(screen.getByLabelText('Keep everything'))
  await save()
  await waitFor(() => expect(saved.at(-1)).toEqual({ keep_months: null }))
  expect(screen.queryByRole('dialog')).toBeNull()
})

test('a time below the minimum is refused', async () => {
  const { saved } = open(12)
  await choose('3')
  await screen.findByText('Enter a whole number from 4 to 600.')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(saved).toEqual([])
})

test('counts that changed are shown again', async () => {
  let counts = some
  open(null, {
    answers: {
      'GET /api/v1/retention/preview': () => Response.json(counts),
      'PUT /api/v1/retention': () => problem(409, 'removal_not_confirmed'),
    },
  })
  await choose('12')
  await dialog().findByText('1,284')
  counts = { ...some, inspections: 1290 }
  await userEvent.click(dialog().getByRole('button', { name: 'Remove these records' }))
  await dialog().findByText('1,290')
  expect(dialog().getByRole('alert').textContent).toContain('The number of records changed in the meantime')
})

test('a time that is shorter by now still asks', async () => {
  open(12, { answers: { 'PUT /api/v1/retention': () => problem(409, 'removal_not_confirmed') } })
  await choose('24')
  await dialog().findByText('1,284')
})

test('after a restore, removal waits until an admin has confirmed what goes', async () => {
  let counts = some
  let backupAt: string | null = '2026-12-30T03:15:00Z'
  const confirmed: unknown[] = []
  open(12, {
    answers: {
      'GET /api/v1/retention': () => Response.json({ keep_months: 12, next_removal: counts, restored_backup_at: backupAt }),
      'POST /api/v1/retention/resume': (_, init) => {
        confirmed.push(JSON.parse(init!.body as string))
        if (confirmed.length === 1) {
          counts = { ...some, inspections: 1290 }
          return problem(409, 'removal_not_confirmed')
        }
        backupAt = null
        return Response.json({ keep_months: 12, next_removal: counts, restored_backup_at: null })
      },
    },
  })
  await screen.findByRole('heading', { name: 'Removal is paused' })
  expect(screen.getByText(/restored from a backup made on Dec 30, 2026/)).toBeDefined()
  expect(screen.getByText(/^Nothing goes while removal is paused/)).toBeDefined()
  await userEvent.click(screen.getByRole('button', { name: 'Continue the removal' }))
  expect(dialog().getByText('Records are kept for 12 months.')).toBeDefined()
  expect(dialog().getByText('1,284')).toBeDefined()
  expect(confirmed).toEqual([])
  await userEvent.click(dialog().getByRole('button', { name: 'Confirm and continue' }))
  await dialog().findByText('1,290')
  expect(dialog().getByRole('alert').textContent).toContain('The number of records changed in the meantime')
  await userEvent.click(dialog().getByRole('button', { name: 'Confirm and continue' }))
  await screen.findByText('Old records are removed again.')
  expect(confirmed).toEqual([{ confirmed: some }, { confirmed: counts }])
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByText('Removal is paused')).toBeNull()
})

test('without a restore, nothing is said about a pause', async () => {
  open(12)
  await screen.findByText('Nothing is due for removal.')
  expect(screen.queryByText('Removal is paused')).toBeNull()
})

test('a legal hold needs a vehicle or days, and days in order', async () => {
  const { placed } = open(null)
  await userEvent.click(await screen.findByRole('button', { name: 'Place a legal hold' }))
  await dialog().findByRole('option', { name: 'T-9 (retired)' })
  await userEvent.selectOptions(dialog().getByLabelText('Vehicle'), 'Every vehicle')
  await userEvent.type(dialog().getByLabelText('Reason'), ' Audit ')
  const place = () => userEvent.click(dialog().getByRole('button', { name: 'Place a legal hold' }))
  await place()
  await dialog().findByText('Choose a vehicle, a first day or a last day.')
  await userEvent.type(dialog().getByLabelText('First day'), '2026-03-05')
  await userEvent.type(dialog().getByLabelText('Last day'), '2026-03-01')
  await place()
  await dialog().findByText('The last day is before the first day.')
  await userEvent.clear(dialog().getByLabelText('Last day'))
  await place()
  await screen.findByText('The legal hold is in place.')
  expect(placed).toEqual([{ reason: 'Audit', from_day: '2026-03-05' }])
})

test('a legal hold is released with a reason, and stays in the list', async () => {
  open(null, { holds: [hold] })
  await screen.findByText('Until Mar 31, 2026')
  expect(await screen.findByText('T-104')).toBeDefined()
  expect(screen.getByText('In force')).toBeDefined()
  await userEvent.click(screen.getByRole('button', { name: 'Release the legal hold: Accident claim' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Release' }))
  await dialog().findByText('Fill in this field.')
  await userEvent.type(dialog().getByLabelText('Reason for the release'), 'Settled')
  await userEvent.click(dialog().getByRole('button', { name: 'Release' }))
  await screen.findByText(/Settled/)
  expect(screen.queryByRole('button', { name: /^Release/ })).toBeNull()
})
