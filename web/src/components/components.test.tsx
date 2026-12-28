// SPDX-License-Identifier: AGPL-3.0-or-later
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, expect, test, vi } from 'vitest'
import { ApiError } from '../api/errors.ts'
import en from '../text/en.json'
import { Filters, useFilters } from './Filters.tsx'
import { NotificationsProvider, useNotify } from './Notifications.tsx'
import { Table, useList } from './Table.tsx'

afterEach(() => vi.useRealTimers())

const units = ['T-1', 'T-2', 'T-3', 'B-1'].map((name) => ({ id: name, name }))

/** Answers as the server does, with two rows on a page. */
const loadUnits = vi.fn(async (search: string, cursor?: string) => {
  const found = units.filter((unit) => unit.name.includes(search))
  const start = cursor ? found.findIndex((unit) => unit.id === cursor) + 1 : 0
  const items = found.slice(start, start + 2)
  return { items, next_cursor: start + 2 < found.length ? items[1].id : null }
})

function Units() {
  const [filters, setFilters] = useFilters(['q'])
  const list = useList(['units', filters], (cursor) => loadUnits(filters.q, cursor))
  return (
    <>
      <Filters filters={[{ name: 'q', label: 'Unit', type: 'search' }]} values={filters} onChange={setFilters} />
      <Table caption="Units" columns={[{ header: 'Unit', cell: (unit) => unit.name }]} list={list} />
    </>
  )
}

function open(address: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[address]}><Units /></MemoryRouter>
    </QueryClientProvider>,
  )
}
const shown = () => screen.queryAllByRole('rowheader').map((cell) => cell.textContent)

test('a list goes forward and back by page, and a filter starts again', async () => {
  open('/')
  await screen.findByText('T-1')
  await userEvent.click(screen.getByRole('button', { name: 'Next' }))
  await screen.findByText('T-3')
  expect(shown()).toEqual(['T-3', 'B-1'])
  expect(screen.getByText('Page 2')).toBeDefined()

  await userEvent.click(screen.getByRole('button', { name: 'Next' })) // there is no page 3
  expect(screen.getByText('Page 2')).toBeDefined()
  await userEvent.click(screen.getByRole('button', { name: 'Previous' }))
  await screen.findByText('T-1')

  await userEvent.click(screen.getByRole('button', { name: 'Next' }))
  await screen.findByText('Page 2')
  await userEvent.type(screen.getByLabelText('Unit'), 'T-')
  await vi.waitFor(() => expect(shown()).toEqual(['T-1', 'T-2']))
  expect(loadUnits).not.toHaveBeenCalledWith('T', undefined) // it waited for a pause
})

test('a filter keeps another one that was set just before it', async () => {
  function TwoFilters() {
    const [filters, setFilters] = useFilters(['site', 'status'])
    const select = (name: string) => ({ name, label: name, type: 'select' as const, options: [{ value: 'one', label: 'One' }] })
    return <Filters filters={[select('site'), select('status')]} values={filters} onChange={setFilters} />
  }
  render(<MemoryRouter><TwoFilters /></MemoryRouter>)
  const site = screen.getByLabelText<HTMLSelectElement>('site')
  const status = screen.getByLabelText<HTMLSelectElement>('status')
  act(() => { // the screen is not drawn again between the two
    fireEvent.change(site, { target: { value: 'one' } })
    fireEvent.change(status, { target: { value: 'one' } })
  })
  expect([site.value, status.value]).toEqual(['one', 'one'])
})

test('filters come from the address and can be cleared', async () => {
  open('/?q=nothing')
  await screen.findByText('Nothing found')
  expect(screen.getByLabelText<HTMLInputElement>('Unit').value).toBe('nothing')
  await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
  await screen.findByText('T-1')
  expect(screen.getByLabelText<HTMLInputElement>('Unit').value).toBe('')
})

test('a list that fails can be tried again', async () => {
  loadUnits.mockRejectedValueOnce(new ApiError('unreachable'))
  open('/')
  expect((await screen.findByRole('alert')).textContent).toMatch(/^The server did not answer/)
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByText('T-1')
})

test('success messages go away by themselves, and errors do not', async () => {
  vi.useFakeTimers()
  function Caller() {
    const notify = useNotify()
    return <button type="button" onClick={() => {
      notify({ tone: 'success', text: 'Saved' })
      notify({ tone: 'error', text: 'Not saved' })
    }}>Save</button>
  }
  render(<NotificationsProvider><Caller /></NotificationsProvider>)
  act(() => screen.getByRole('button', { name: 'Save' }).click())
  expect(screen.getByText('Saved')).toBeDefined()
  act(() => vi.advanceTimersByTime(60_000))
  expect(screen.queryByText('Saved')).toBeNull()
  act(() => screen.getByRole('button', { name: 'Dismiss' }).click())
  expect(screen.queryByText('Not saved')).toBeNull()
})

test('no text says that a vehicle is safe or compliant', () => {
  expect(JSON.stringify(en)).not.toMatch(/\b(safe|compliant|roadworthy)\b/i)
})
