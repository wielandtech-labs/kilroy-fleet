// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test } from 'vitest'
import type { Webhook, WebhookDelivery } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const secret = 'whsec_c2VjcmV0'
const webhook: Webhook = { id: 'one', url: 'https://shop.example.com/kilroy', event_types: ['hold.placed', 'defect.reported'], created_at: '2026-12-01T08:00:00Z' }

function open(path: string, answers: Parameters<typeof fakeServer>[1] = {}, user = userWith('admin'), webhooks = [webhook]) {
  const server = fakeServer(user, {
    'GET /api/v1/webhooks': () => Response.json({ items: webhooks, next_cursor: null }),
    'POST /api/v1/webhooks': (_, init) => {
      webhooks = [...webhooks, { ...webhook, ...JSON.parse(init!.body as string), id: 'new' }]
      return Response.json({ webhook: webhooks.at(-1), secret }, { status: 201 })
    },
    'PATCH /api/v1/webhooks/one': (_, init) => {
      webhooks = [{ ...webhook, ...JSON.parse(init!.body as string) }]
      return Response.json(webhooks[0])
    },
    'DELETE /api/v1/webhooks/one': () => {
      webhooks = []
      return new Response(null, { status: 204 })
    },
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return { server, stored: () => webhooks }
}

const dialog = () => within(screen.getByRole('dialog'))

test('a new webhook shows its secret once', async () => {
  const { stored } = open('/webhooks', {}, undefined, [])
  await screen.findByText('No webhooks yet')
  await userEvent.click(screen.getByRole('button', { name: 'Add a webhook' }))
  await userEvent.type(dialog().getByLabelText('Address'), 'shop.example.com')
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await dialog().findByText('Enter a web address that starts with https://.')
  expect(dialog().getByText('Choose at least one.')).toBeDefined()

  await userEvent.clear(dialog().getByLabelText('Address'))
  await userEvent.type(dialog().getByLabelText('Address'), ' https://shop.example.com/new ')
  await userEvent.click(dialog().getByLabelText('Hold placed'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await screen.findByRole('heading', { name: 'Secret of the webhook' })
  expect(dialog().getByLabelText<HTMLInputElement>('Secret').value).toBe(secret)
  expect(stored()[0]).toMatchObject({ url: 'https://shop.example.com/new', event_types: ['hold.placed'] })

  const clicks = userEvent.setup() // which also stands in for the clipboard
  await clicks.click(dialog().getByRole('button', { name: 'Copy secret' }))
  await screen.findByText('The secret is copied.')
  expect(await navigator.clipboard.readText()).toBe(secret)
  await clicks.click(dialog().getByRole('button', { name: 'Close' }))
  expect(screen.queryByDisplayValue(secret)).toBeNull()
  expect(screen.getByRole('link', { name: 'https://shop.example.com/new' })).toBeDefined()
})

test('closing the form during a slow save still shows the secret', async () => {
  let answer = () => {}
  open('/webhooks', {
    'POST /api/v1/webhooks': () => new Promise((resolve) => { answer = () => resolve(Response.json({ webhook, secret }, { status: 201 })) }),
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Add a webhook' }))
  await userEvent.type(dialog().getByLabelText('Address'), 'https://shop.example.com')
  await userEvent.click(dialog().getByLabelText('Hold placed'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Cancel' }))
  answer()
  await waitFor(() => expect(screen.getByDisplayValue(secret)).toBeDefined())
})

test('an address in a private network is refused in plain words', async () => {
  open('/webhooks', { 'PATCH /api/v1/webhooks/one': () => problem(422, 'address_not_allowed') })
  await userEvent.click(await screen.findByRole('button', { name: `Edit ${webhook.url}` }))
  expect(dialog().getByLabelText<HTMLInputElement>('Defect reported').checked).toBe(true)
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await dialog().findByText(/leads to a private network/)
})

test('a webhook can be changed and deleted', async () => {
  const { stored } = open('/webhooks')
  await userEvent.click(await screen.findByRole('button', { name: `Edit ${webhook.url}` }))
  await userEvent.click(dialog().getByLabelText('Defect reported'))
  await userEvent.click(dialog().getByRole('button', { name: 'Save' }))
  await screen.findByText('The webhook is saved.')
  expect(stored()[0].event_types).toEqual(['hold.placed'])
  expect(screen.queryByRole('dialog')).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: `Delete ${webhook.url}` }))
  await userEvent.click(dialog().getByRole('button', { name: 'Delete' }))
  await screen.findByText('The webhook is deleted.')
  expect(stored()).toEqual([])
})

test('the delivery log says what happened with every try', async () => {
  const deliveries: WebhookDelivery[] = [
    { id: 'b', event_id: 'event-b', event_type: 'defect.reported', event_at: '2026-12-02T08:00:00Z', status: 'pending', attempts: [] },
    {
      id: 'a', event_id: 'event-a', event_type: 'hold.placed', event_at: '2026-12-01T08:00:00Z', status: 'delivered',
      attempts: [
        { number: 1, at: '2026-12-01T08:00:01Z', error: 'timeout' },
        { number: 2, at: '2026-12-01T08:00:20Z', error: 'bad_status', response_status: 503 },
        { number: 3, at: '2026-12-01T08:01:20Z', response_status: 204 },
      ],
    },
  ]
  open('/webhooks/one', { 'GET /api/v1/webhooks/one/deliveries': () => Response.json({ items: deliveries, next_cursor: null }) })
  await screen.findByText('Delivered')
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['Defect reported', 'Hold placed'])
  const tries = within(screen.getByRole('table')).getAllByRole('listitem').map((item) => item.textContent?.replace(/^.*[AP]M: /, ''))
  expect(tries).toEqual(['no answer in time', 'answered with 503', 'answered with 204'])
  expect(screen.getByText('Not delivered yet')).toBeDefined()
})

test('only admins can open the webhooks', async () => {
  const { server } = open('/webhooks', {}, userWith('manager'))
  await screen.findByRole('heading', { level: 1, name: 'You cannot open this page' })
  expect(server.fetch.mock.calls.some(([url]) => url.startsWith('/api/v1/webhooks'))).toBe(false)
})
