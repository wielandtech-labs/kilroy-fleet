// SPDX-License-Identifier: AGPL-3.0-or-later
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import type { SignInSettings, User } from '../../api/client.gen.ts'
import App from '../../App.tsx'
import { fakeServer, problem, userWith } from '../../test/server.ts'

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
})

const meta = { server_version: '1.0.0', organization_name: 'Example Freight', minimum_app_version: '0.0.0', public_url: 'https://kilroy.example.com', work_accounts: true }
const withWorkAccounts = { 'GET /api/v1/meta': () => Response.json(meta) }
const sam: User = { id: 'sam', name: 'Sam Ortiz', email: 'sam@example.com', roles: ['driver'], permissions: [], active: true }

function open(path: string, answers: Parameters<typeof fakeServer>[1] = {}, user: User | null = userWith('admin')) {
  const server = fakeServer(user, {
    'GET /api/v1/users': () => Response.json({ items: [userWith('admin'), sam], next_cursor: null }),
    'GET /api/v1/users/names': () => Response.json({ items: [], next_cursor: null }),
    'GET /api/v1/devices': () => Response.json({ items: [], next_cursor: null }),
    ...answers,
  })
  window.history.pushState(null, '', path)
  render(<App />)
  return server
}

const dialog = () => within(screen.getByRole('dialog'))
const sent = (init?: RequestInit) => JSON.parse(init!.body as string)

test('the sign-in page offers work accounts only if there are any', async () => {
  open('/', {}, null)
  await screen.findByLabelText('Password')
  await screen.findByText('Example Freight')
  expect(screen.queryByRole('link')).toBeNull()
})

test('signing in with a work account leads back to the page that was asked for', async () => {
  open('/defects?status=open', withWorkAccounts, null)
  const link = await screen.findByRole('link', { name: 'Sign in with your work account' })
  const url = new URL(link.getAttribute('href')!, 'https://kilroy.example.com')
  expect(url.pathname).toBe('/api/v1/oidc/start')
  expect([...url.searchParams]).toEqual([['return_to', '/defects?status=open']])
})

test.each([
  ['no_account', /^No active user here has the email address/],
  ['something_new', /^Signing in with your work account did not work/],
])('a failed sign-in says why: %s', async (code, text) => {
  open(`/defects?status=open&problem=${code}`, withWorkAccounts, null)
  expect((await screen.findByRole('alert')).textContent).toMatch(text)
  await waitFor(() => expect(window.location.search).toBe('?status=open'))
  const link = await screen.findByRole('link', { name: 'Sign in with your work account' })
  expect(link.getAttribute('href')).not.toContain('problem')
})

test('a failed confirmation says why to someone who is signed in', async () => {
  open('/users?problem=not_confirmed')
  await screen.findByText(/^Your work account did not confirm/)
  await waitFor(() => expect(window.location.search).toBe(''))
})

test('a password that is not allowed any more says what to do', async () => {
  open('/', { ...withWorkAccounts, 'POST /api/v1/session': () => problem(403, 'work_account_required') }, null)
  await userEvent.type(await screen.findByLabelText('Email address'), 'sam@example.com')
  await userEvent.type(screen.getByLabelText('Password'), 'a long password{Enter}')
  expect((await screen.findByRole('alert')).textContent).toBe('You can only sign in with your work account.')
})

const noProvider: SignInSettings = { provider: null, redirect_uri: 'https://kilroy.example.com/api/v1/oidc/callback', work_account_roles: [], emergency_admin_id: null, pin_offline_days: 7 }

function openSettings(saved: SignInSettings, answer?: () => Response) {
  const saves: unknown[] = []
  open('/sign-in-settings', {
    'GET /api/v1/sign-in-settings': () => Response.json(saved),
    'PUT /api/v1/sign-in-settings': (_, init) => {
      const body = sent(init)
      saves.push(body)
      return answer?.() ?? Response.json({ ...saved, ...body, provider: body.provider && { issuer: body.provider.issuer, client_id: body.provider.client_id } })
    },
  })
  return saves
}

test('an admin connects a provider and requires it, with an emergency admin', async () => {
  const saves = openSettings(noProvider)
  await userEvent.click(await screen.findByLabelText('Let people sign in with a work account'))
  expect(screen.getByLabelText<HTMLInputElement>('Redirect address').value).toBe(noProvider.redirect_uri)
  await userEvent.type(screen.getByLabelText('Issuer address'), 'http://login.example.com')
  await userEvent.click(screen.getByLabelText('Manager'))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('Enter an address that starts with https://.')
  expect(screen.getAllByText('Fill in this field.')).toHaveLength(2)
  screen.getByText('Choose one', { selector: '.field-error' })

  await userEvent.clear(screen.getByLabelText('Issuer address'))
  await userEvent.type(screen.getByLabelText('Issuer address'), 'https://login.example.com')
  await userEvent.type(screen.getByLabelText('Client ID'), 'kilroy')
  await userEvent.type(screen.getByLabelText('Client secret'), 'hush')
  await userEvent.selectOptions(screen.getByLabelText('Emergency admin'), 'Dana Reyes')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByText('The settings are saved.')
  expect(saves).toEqual([{
    provider: { issuer: 'https://login.example.com', client_id: 'kilroy', client_secret: 'hush' },
    work_account_roles: ['manager'], emergency_admin_id: 'user-admin', pin_offline_days: 7,
  }])
  await waitFor(() => expect(screen.getByLabelText<HTMLInputElement>('Client secret').value).toBe(''))
})

test('the client secret stays unless the provider changes', async () => {
  const provider = { issuer: 'https://login.example.com', client_id: 'kilroy' }
  const saves = openSettings({ ...noProvider, provider })
  const days = await screen.findByLabelText('Days without a connection')
  await userEvent.clear(days)
  await userEvent.type(days, '31{Enter}')
  await screen.findByText('Enter a number from 0 to 30.')
  await userEvent.clear(days)
  await userEvent.type(days, '0{Enter}')
  await screen.findByText('The settings are saved.')
  expect(saves).toEqual([{ provider, work_account_roles: [], emergency_admin_id: null, pin_offline_days: 0 }])

  await userEvent.type(screen.getByLabelText('Issuer address'), '/other{Enter}')
  await screen.findByText('Fill in this field.')
  expect(saves).toHaveLength(1)
})

test('an emergency admin whom the server refuses is explained at the field', async () => {
  openSettings(
    { ...noProvider, provider: { issuer: 'https://login.example.com', client_id: 'kilroy' }, work_account_roles: ['admin'], emergency_admin_id: 'user-admin' },
    () => problem(409, 'emergency_admin'),
  )
  await userEvent.click(await screen.findByRole('button', { name: 'Save' }))
  await screen.findByText('Choose an active admin who has a password.')
})

test('a manager can open neither the settings nor the list of phones', async () => {
  const server = open('/sign-in-settings', {}, userWith('manager'))
  await screen.findByRole('heading', { level: 1, name: 'You cannot open this page' })
  await userEvent.click(screen.getByRole('link', { name: 'Connect phones' }))
  await screen.findByRole('heading', { level: 1, name: 'Connect phones' })
  expect(screen.queryByRole('heading', { name: 'Phones for PINs' })).toBeNull()
  expect(server.fetch.mock.calls.some(([url]) => /sign-in-settings|enrolled-phones/.test(url))).toBe(false)
})

test('a driver gets a temporary PIN, which is shown once', async () => {
  let signIn = { driver_code: null as string | null, pin_status: 'none', work_account: false }
  open('/users/sam', {
    'GET /api/v1/users/sam/sign-in': () => Response.json(signIn),
    'PUT /api/v1/users/sam/pin': (_, init) => {
      const { driver_code: code } = sent(init)
      if (code === 'D1') return problem(409, 'driver_code_taken')
      signIn = { ...signIn, driver_code: code, pin_status: 'temporary' }
      return Response.json({ driver_code: code, pin: '493817', expires_at: '2026-12-29T08:00:00Z' })
    },
    'DELETE /api/v1/users/sam/pin': () => {
      signIn = { ...signIn, driver_code: null, pin_status: 'none' }
      return new Response(null, { status: 204 })
    },
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Give a PIN' }))
  const code = dialog().getByLabelText('Driver code')
  await userEvent.type(code, 'D 1{Enter}')
  await dialog().findByText('Use only letters, digits and hyphens.')
  await userEvent.clear(code)
  await userEvent.type(code, 'D1{Enter}')
  await dialog().findByText(/^Someone else has this driver code/)
  await userEvent.type(code, '2{Enter}')
  expect((await screen.findByLabelText<HTMLInputElement>('Temporary PIN')).value).toBe('493817')
  await userEvent.click(dialog().getByRole('button', { name: 'Close' }))
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(screen.queryByDisplayValue('493817')).toBeNull()
  screen.getByText('Temporary, not used yet')

  await userEvent.click(screen.getByRole('button', { name: 'Remove the PIN' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Remove the PIN' }))
  await screen.findByText('The PIN is removed.')
  await screen.findByRole('button', { name: 'Give a PIN' })
})

test('a work account can be unlinked, and only drivers can get a PIN', async () => {
  let linked = true
  open('/users/user-admin', {
    'GET /api/v1/users/user-admin/sign-in': () => Response.json({ driver_code: null, pin_status: 'none', work_account: linked }),
    'DELETE /api/v1/users/user-admin/work-account': () => {
      linked = false
      return new Response(null, { status: 204 })
    },
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Unlink the work account' }))
  expect(screen.queryByRole('button', { name: 'Give a PIN' })).toBeNull()
  await userEvent.click(dialog().getByRole('button', { name: 'Unlink the work account' }))
  await screen.findByText('The work account is unlinked.')
  await screen.findByText('Not linked')
})

test('an admin removes a phone', async () => {
  let phones = [{ id: 'yard', name: 'Yard phone 3', enrolled_by: 'user-admin', enrolled_at: '2026-12-02T08:00:00Z' }]
  open('/enroll', {
    'GET /api/v1/enrolled-phones': () => Response.json({ items: phones, next_cursor: null }),
    'DELETE /api/v1/enrolled-phones/yard': () => {
      phones = []
      return new Response(null, { status: 204 })
    },
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Remove Yard phone 3' }))
  await userEvent.click(dialog().getByRole('button', { name: 'Remove' }))
  await screen.findByText('The phone is removed.')
  await screen.findByText('No phones yet')
})
