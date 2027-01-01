// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test } from 'vitest'
import App from '../../App.tsx'
import type { Role } from '../../api/client.gen.ts'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  // jsdom has no dialogs that open.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const list = (items: unknown[]) => () => Response.json({ items, next_cursor: null })
const summary = { id: 'd1', vehicle_type_id: 'van', inspection_type: 'pre_trip', revision: 1, updated_at: '2026-12-28T08:00:00Z' }
const horn = { id: 'c1', name: 'Horn', instructions: '', allowed_answers: ['defect', 'ok'], defect_needs_photo: false, default_severity: 'safety', fmcsa_items: ['horn'] }
const draft = { ...summary, zones: [{ id: 'z1', name: 'Cab', requires_scan: true, components: [horn] }] }

function open(path: string, role: Role = 'admin', answers: Parameters<typeof fakeServer>[1] = {}) {
  const server = fakeServer(userWith(role), {
    'GET /api/v1/vehicle-types': list([{ id: 'van', name: 'Van', inspection_types: ['pre_trip'], rule_set: 'fmcsa_396' }]),
    'GET /api/v1/vehicles': list([]),
    'GET /api/v1/template-versions': list([]),
    'GET /api/v1/template-drafts': list([summary]),
    'GET /api/v1/template-drafts/d1': () => Response.json(draft),
    'GET /api/v1/template-drafts/d1/coverage': () => Response.json({ checked: true, uncovered_items: [] }),
    'PUT /api/v1/template-drafts/d1': (_, init) => {
      const { revision, zones } = JSON.parse(init!.body as string)
      const id = (old: string | undefined, name: string) => old ?? `id of ${name}`
      return Response.json({
        ...summary, revision: revision + 1,
        zones: zones.map((z: typeof draft.zones[0]) => ({ ...z, id: id(z.id, z.name), components: z.components.map((c) => ({ ...c, id: id(c.id, c.name) })) })),
      })
    },
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}
const sent = (server: ReturnType<typeof open>, method: string) =>
  server.fetch.mock.calls.filter(([, init]) => init?.method === method).map(([, init]) => JSON.parse(init!.body as string))

async function addZone(name: string) {
  await userEvent.click(await screen.findByRole('button', { name: 'Add a zone' }))
  await userEvent.type(screen.getByLabelText('Name'), `${name}{Enter}`)
}

test('a manager sees no drafts and does not ask for them', async () => {
  const server = open('/templates', 'manager')
  await screen.findByRole('link', { name: 'Van, Pre-trip' })
  expect(screen.queryByRole('columnheader', { name: 'Draft' })).toBeNull()
  expect(server.fetch.mock.calls.some(([url]) => url.includes('template-drafts'))).toBe(false)
})

test('changes made while a save is on its way are kept', async () => {
  let answer = () => {}
  const server = open('/templates/drafts/d1')
  const put = server.answers['PUT /api/v1/template-drafts/d1']
  server.answers['PUT /api/v1/template-drafts/d1'] = async (url, init) => {
    await new Promise<void>((resolve) => { answer = resolve })
    return put(url, init)
  }
  await addZone('Front')
  await userEvent.click(screen.getByRole('button', { name: 'Save draft' }))
  await addZone('Rear')
  answer()
  await expect.poll(() => screen.getByRole('button', { name: 'Save draft' }).getAttribute('aria-disabled')).toBe('false')
  expect(screen.getByText('You have unsaved changes.')).toBeDefined()

  server.answers['PUT /api/v1/template-drafts/d1'] = put
  await userEvent.click(screen.getByRole('button', { name: 'Save draft' }))
  await screen.findByText('All changes are saved.')
  const [first, second] = sent(server, 'PUT')
  expect(first.revision).toBe(1)
  expect(second.revision).toBe(2)
  expect(second.zones.map(({ id, name }: { id?: string; name: string }) => [id, name])).toEqual([['z1', 'Cab'], ['id of Front', 'Front'], [undefined, 'Rear']])
})

test('a draft that was saved elsewhere can be loaded again', async () => {
  const server = open('/templates/drafts/d1', 'admin', { 'PUT /api/v1/template-drafts/d1': () => problem(409, 'draft_changed') })
  await addZone('Front')
  await userEvent.click(screen.getByRole('button', { name: 'Save draft' }))
  expect((await screen.findByRole('alert')).textContent).toMatch(/^This draft was saved somewhere else/)
  expect(screen.getAllByRole('heading', { name: 'Front' })).not.toHaveLength(0) // still there to copy from
  server.answers['GET /api/v1/template-drafts/d1'] = () => Response.json({ ...draft, revision: 5, zones: [{ ...draft.zones[0], name: 'Driver area' }] })
  await userEvent.click(screen.getByRole('button', { name: /^Discard my changes/ }))
  await screen.findAllByRole('heading', { name: 'Driver area' })
  expect(screen.getByText('All changes are saved.')).toBeDefined()
})

test('items that only the server finds uncovered need a confirmation too', async () => {
  const server = open('/templates/drafts/d1', 'admin', {
    'GET /api/v1/template-drafts/d1/coverage': () => Response.json({ checked: false, uncovered_items: [] }),
    'POST /api/v1/template-drafts/d1/publish': () =>
      Response.json({ title: '', status: 422, code: 'items_uncovered', uncovered_items: ['tires'] }, { status: 422 }),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await dialog.findByText('No active vehicle has the type “Van” yet.')
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  await dialog.findByText('No component covers these FMCSA items: Tires.')
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' })) // not confirmed
  await userEvent.click(dialog.getByLabelText('Publish without covering these items'))
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  await expect.poll(() => sent(server, 'POST')).toEqual([
    { revision: 1, confirmed_uncovered_items: [] }, { revision: 1, confirmed_uncovered_items: ['tires'] },
  ])
})

test('the publish dialog waits for the number of vehicles', async () => {
  const server = open('/templates/drafts/d1', 'admin', { 'GET /api/v1/vehicles': () => problem(400, 'bad_request') })
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await dialog.findByRole('alert')
  expect(dialog.queryByRole('button', { name: 'Publish' })).toBeNull()
  server.answers['GET /api/v1/vehicles'] = list([{ id: 'v', unit_number: 'V-1', type_id: 'van', status: 'active' }])
  await userEvent.click(dialog.getByRole('button', { name: 'Try again' }))
  await dialog.findByText('This affects 1 active vehicle of the type “Van”.')
})

test('a zone name is used once, and a component needs a severity', async () => {
  open('/templates/drafts/d1')
  await addZone('cab ')
  await screen.findByText('Another zone has this name.')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await userEvent.click(screen.getByRole('button', { name: 'Add a component to Cab' }))
  await userEvent.type(screen.getByLabelText('Name'), 'Seat{Enter}')
  await screen.findByText('Fill in this field.')
  expect(document.activeElement).toBe(screen.getByLabelText('Severity of a defect'))
})

test('a publish that is refused because of another save offers to load the draft again', async () => {
  const server = open('/templates/drafts/d1', 'admin', { 'POST /api/v1/template-drafts/d1/publish': () => problem(409, 'draft_changed') })
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(await dialog.findByLabelText('Publish without covering these items'))
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  const reload = await screen.findByRole('button', { name: /^Discard my changes/ })
  expect(screen.queryByRole('dialog')).toBeNull()

  server.answers['GET /api/v1/template-drafts/d1'] = () => problem(400, 'bad_request')
  await userEvent.click(reload)
  await screen.findByText(/^The server did not accept these details/)
  server.answers['GET /api/v1/template-drafts/d1'] = () => problem(404, 'not_found') // published by now
  await userEvent.click(reload)
  await screen.findByRole('heading', { level: 1, name: 'Page not found' })
})

test('the publish dialog stays open while the server works', async () => {
  open('/templates/drafts/d1', 'admin', { 'POST /api/v1/template-drafts/d1/publish': () => new Promise(() => {}) })
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(await dialog.findByLabelText('Publish without covering these items'))
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Close' }))
  expect(screen.getByRole('dialog')).toBeDefined()
})

test('unsaved changes are still there after signing in again', async () => {
  const server = open('/templates/drafts/d1')
  await addZone('Front')
  const put = server.answers['PUT /api/v1/template-drafts/d1']
  server.answers['PUT /api/v1/template-drafts/d1'] = () => problem(401, 'unauthenticated')
  server.next = server.user
  await userEvent.click(screen.getByRole('button', { name: 'Save draft' }))
  await userEvent.type(await screen.findByLabelText('Email address'), 'dana@example.com')
  await userEvent.type(screen.getByLabelText('Password'), 'a long password{Enter}')
  await screen.findByText('You have unsaved changes.')
  server.answers['PUT /api/v1/template-drafts/d1'] = put
  await userEvent.click(screen.getByRole('button', { name: 'Save draft' }))
  await screen.findByText('All changes are saved.')
  expect(sent(server, 'PUT').at(-1).zones.map(({ name }: { name: string }) => name)).toEqual(['Cab', 'Front'])
})

test('publishing without edits still shares zones with the other templates', async () => {
  const other = { ...summary, id: 'd2', inspection_type: 'post_trip' }
  const server = open('/templates/drafts/d1', 'admin', {
    'GET /api/v1/template-drafts': list([summary, other]),
    'GET /api/v1/template-drafts/d2': () => Response.json({ ...other, zones: [{ ...draft.zones[0], id: 'shared', components: [] }] }),
    'POST /api/v1/template-drafts/d1/publish': () => new Promise(() => {}),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(await dialog.findByLabelText('Publish without covering these items'))
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  await expect.poll(() => sent(server, 'PUT').map(({ zones }) => zones[0].id)).toEqual(['shared'])
})

test.each([
  { leaves: false, then: 'the editor opens', path: '/templates/drafts/d1' },
  { leaves: true, then: 'someone who left stays where they are', path: '/templates' },
])('when a draft that was started slowly is there, $then', async ({ leaves, path }) => {
  let finish = () => {}
  const server = open('/templates/van/pre_trip', 'admin', {
    'GET /api/v1/template-drafts': list([]),
    'POST /api/v1/template-drafts': () => new Promise((resolve) => { finish = () => resolve(Response.json(draft)) }),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Start with an empty draft' }))
  await expect.poll(() => sent(server, 'POST')).toHaveLength(1)
  if (leaves) {
    await userEvent.click(screen.getByRole('link', { name: 'All templates' }))
    await screen.findByRole('heading', { level: 1, name: 'Templates' })
  }

  server.answers['GET /api/v1/template-drafts'] = list([summary])
  finish()
  // The list shows the draft just before the editor would open.
  if (leaves) await screen.findByRole('link', { name: /^Saved/ })
  else await screen.findByRole('button', { name: 'Save draft' })
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(window.location.pathname).toBe(path)
})

test.each([
  { leaves: false, then: 'the new version opens', path: '/templates/versions/v1' },
  { leaves: true, then: 'someone who went back stays where they are', path: '/templates' },
])('when a draft that was published slowly is a version, $then', async ({ leaves, path }) => {
  let finish = () => {}
  const version = { ...draft, id: 'v1', number: 1, rule_set: 'fmcsa_396', published_at: '2026-12-28T09:00:00Z', uncovered_items: [] }
  const server = open('/templates', 'admin', {
    'GET /api/v1/template-versions/v1': () => Response.json(version),
    'POST /api/v1/template-drafts/d1/publish': () => new Promise((resolve) => { finish = () => resolve(Response.json(version)) }),
  })
  await userEvent.click(await screen.findByRole('link', { name: /^Saved/ }))
  await userEvent.click(await screen.findByRole('button', { name: 'Publish' }))
  const dialog = within(screen.getByRole('dialog'))
  await userEvent.click(await dialog.findByLabelText('Publish without covering these items'))
  await userEvent.click(dialog.getByRole('button', { name: 'Publish' }))
  await expect.poll(() => sent(server, 'POST')).toHaveLength(1)
  if (leaves) {
    window.history.back()
    await screen.findByRole('heading', { level: 1, name: 'Templates' })
  }

  server.answers['GET /api/v1/template-drafts'] = list([])
  server.answers['GET /api/v1/template-versions'] = list([version])
  finish()
  await screen.findByText('Van, Pre-trip, version 1 is published.')
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(window.location.pathname).toBe(path)
  expect(screen.queryByRole('dialog')).toBeNull()
})
