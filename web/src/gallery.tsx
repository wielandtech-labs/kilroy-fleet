// SPDX-License-Identifier: AGPL-3.0-or-later

// Every shared component with made-up data, at /gallery.html while developing. Browser tests
// use it too. It is not part of the built dashboard, so its text is not in en.json.
import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { useForm } from 'react-hook-form'
import { QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router'
import { DefectStatus, ExpectedStatus, ScanVerdict, TagStatus, VehicleStatus } from './api/client.gen.ts'
import { ApiError } from './api/errors.ts'
import Dialog from './components/Dialog.tsx'
import EmptyState from './components/EmptyState.tsx'
import { Filters, useFilters } from './components/Filters.tsx'
import { CheckboxField, Form, SelectField, TextAreaField, TextField } from './components/Form.tsx'
import { NotificationsProvider, useNotify } from './components/Notifications.tsx'
import StatusBadge from './components/StatusBadge.tsx'
import { Table, useList } from './components/Table.tsx'
import { newQueryClient } from './session.ts'
import './styles.css'

const statuses = Object.values(VehicleStatus)
const units = Array.from({ length: 25 }, (_, i) => ({
  id: `unit-${i + 1}`,
  number: `T-${100 + i}`,
  site: ['North yard', 'South yard'][i % 2],
  status: statuses[i % 3],
  miles: 90_000 + i * 7_321,
}))
type Unit = (typeof units)[number]

async function loadUnits(q: string, status: string, cursor?: string) {
  const found = units.filter((u) => u.number.includes(q) && (!status || u.status === status))
  const start = cursor ? found.findIndex((u) => u.id === cursor) + 1 : 0
  const items = found.slice(start, start + 10)
  return { items, next_cursor: start + 10 < found.length ? items[9].id : null }
}

function Units() {
  const [filters, setFilters] = useFilters(['q', 'status'])
  const list = useList<Unit>(['units', filters], (cursor) => loadUnits(filters.q, filters.status, cursor))
  return (
    <section>
      <h2>Table and filters</h2>
      <Filters
        filters={[
          { name: 'q', label: 'Unit number', type: 'search' },
          { name: 'status', label: 'Status', type: 'select', options: statuses.map((value) => ({ value, label: value })) },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption="Units" list={list}
        columns={[
          { header: 'Unit', cell: (u) => u.number },
          { header: 'Site', cell: (u) => u.site },
          { header: 'Status', cell: (u) => <StatusBadge kind="vehicle" value={u.status} /> },
          { header: 'Miles', cell: (u) => u.miles.toLocaleString('en'), numeric: true },
        ]}
      />
    </section>
  )
}

function DialogForm() {
  const [open, setOpen] = useState(false)
  const notify = useNotify()
  const { register, handleSubmit, reset, formState: { errors } } = useForm<{ name: string; site: string; notes: string; spare: boolean }>()
  const close = () => { setOpen(false); reset() }
  return (
    <section>
      <h2>Dialog, form and notifications</h2>
      <div className="buttons">
        <button type="button" onClick={() => setOpen(true)}>Add a unit</button>
        <button type="button" className="danger" onClick={() => notify({ tone: 'error', text: 'The unit was not retired.' })}>Retire</button>
      </div>
      {open && (
        <Dialog title="Add a unit" onClose={close}>
          <Form
            submit="Save" busy={false} actions={<button type="button" onClick={close}>Cancel</button>}
            onSubmit={handleSubmit(() => { close(); notify({ tone: 'success', text: 'The unit was added.' }) })}
          >
            <TextField label="Unit number" hint="As painted on the door." error={errors.name?.message} {...register('name', { required: 'Fill in this field.' })} />
            <SelectField label="Site" options={[{ value: 'north', label: 'North yard' }]} error={errors.site?.message} {...register('site', { required: 'Fill in this field.' })} />
            <TextAreaField label="Notes" {...register('notes')} />
            <CheckboxField label="Spare unit" hint="Not used every day." {...register('spare')} />
          </Form>
        </Dialog>
      )}
    </section>
  )
}

function Badges() {
  return (
    <section>
      <h2>Status badges</h2>
      <p>{Object.values(VehicleStatus).map((value) => <StatusBadge key={value} kind="vehicle" value={value} />)}</p>
      <p>{Object.values(DefectStatus).map((value) => <StatusBadge key={value} kind="defect" value={value} />)}</p>
      <p>{Object.values(ExpectedStatus).map((value) => <StatusBadge key={value} kind="expected" value={value} />)}</p>
      <p>{Object.values(ScanVerdict).map((value) => <StatusBadge key={value} kind="scan" value={value} />)}</p>
      <p>{Object.values(TagStatus).map((value) => <StatusBadge key={value} kind="tag" value={value} />)}</p>
    </section>
  )
}

function Refused() {
  return (
    <section>
      <h2>A form that the server refused</h2>
      <Form submit="Save" busy={false} error={new ApiError('forbidden', 403)} onSubmit={() => {}}>
        <TextField label="Site name" error="Fill in this field." />
      </Form>
    </section>
  )
}

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={newQueryClient()}>
    <NotificationsProvider>
      <BrowserRouter>
        <main className="gallery">
          <h1>Shared components</h1>
          <Units />
          <DialogForm />
          <Badges />
          <section>
            <h2>Empty state</h2>
            <EmptyState title="No sites yet" action={<button type="button" className="primary">Add a site</button>}>
              Vehicles belong to a site, so start here.
            </EmptyState>
          </section>
          <Refused />
        </main>
      </BrowserRouter>
    </NotificationsProvider>
  </QueryClientProvider>,
)
