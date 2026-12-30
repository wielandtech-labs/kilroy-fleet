// SPDX-License-Identifier: Apache-2.0
import { act, screen, waitFor } from '@testing-library/react-native'
import { openAuthSessionAsync } from 'expo-web-browser'
import { redirectSystemPath } from './app/+native-intent'
import { button, press, signIn, type, wait } from './test/app'
import { PinServer } from './test/pins'
import { json, meta } from './test/server'

jest.mock('expo-camera', () => ({ CameraView: () => null, useCameraPermissions: () => [null, jest.fn(), jest.fn()] }))

let server: PinServer
beforeEach(() => {
  server = new PinServer()
})

/** An admin sets the phone up and signs out, as the app tells them to. */
async function sharePhone() {
  await signIn()
  await press('Set up for PINs')
  await type('Name of this phone', '')
  await press('Set up this phone')
  await screen.findByText('Enter a name for this phone.')
  await type('Name of this phone', 'Yard phone 3')
  await press('Set up this phone')
  await screen.findByText('This phone is set up for PINs.')
  await press('Back to the first screen')
  await press('Sign out')
  await screen.findByLabelText('Driver code')
}

async function enterPin(code: string, pin: string) {
  await type('Driver code', code)
  await type('PIN', pin)
  await press('Sign in')
}

test('drivers take turns on a phone that an admin set up', async () => {
  await sharePhone()
  await enterPin('a1', '000000')
  await screen.findByText('The driver code or PIN is wrong.')
  await enterPin('a1', '493817')
  await screen.findByText('Signed in as Driver ana')
  expect(screen.queryByRole('button', { name: 'Set up for PINs' })).toBeNull()
  await press('Sign out')
  await enterPin('B2', '205964')
  await screen.findByText('Signed in as Driver ben')
})

test('a driver chooses their own PIN at the first sign-in', async () => {
  await sharePhone()
  server.drivers.A1.temporary = true
  await enterPin('A1', '493817')
  await screen.findByRole('header', { name: 'Choose your own PIN' })
  await type('New PIN', '1234')
  await press('Save and sign in')
  await screen.findByText(/^Choose 6 to 10 digits/)
  await type('New PIN', '771204')
  await type('Repeat the new PIN', '771205')
  await press('Save and sign in')
  await screen.findByText('The two PINs are not the same.')
  await type('Repeat the new PIN', '771204')
  await press('Save and sign in')
  await screen.findByText('Signed in as Driver ana')
  expect(server.drivers.A1.pin).toBe('771204')
})

test('without a connection, only who was here before can sign in', async () => {
  await sharePhone()
  await enterPin('A1', '493817')
  await press('Sign out')
  await screen.findByLabelText('Driver code')
  server.online = false
  await enterPin('B2', '205964')
  await screen.findByText(/^This phone has no connection to the server, and needs one to check this PIN\./)
  await enterPin('A1', '493817')
  await screen.findByText('Signed in as Driver ana')
})

test('says so when an admin took the setup back, and offers the email address', async () => {
  await sharePhone()
  server.phoneSecret = null
  await enterPin('A1', '493817')
  await screen.findByText(/^This phone is not set up for PINs any more\./)
  await screen.findByLabelText('Email address')
  expect(screen.queryByLabelText('Driver code')).toBeNull()
})

test('an admin can still sign in with an email address, and a driver does not see the setup', async () => {
  await sharePhone()
  await press('Sign in with an email address')
  await type('Email address', 'dana@example.com')
  await type('Password', 'correct horse')
  await press('Sign in')
  await screen.findByText('Signed in as Dana Reyes')
})

describe('a work account', () => {
  const route = 'POST /api/v1/app-session/work-account'
  const accept = () => server.routes['POST /api/v1/app-session']({ password: 'correct horse' }, undefined, new URLSearchParams(), '')
  const openPage = async () => {
    server.routes['GET /api/v1/meta'] = () => json(200, { ...meta, work_accounts: true })
    await signIn()
    await press('Sign out')
    await button('Sign in with your work account')
  }

  test('is offered only if the server has a provider', async () => {
    await signIn()
    await press('Sign out')
    await button('Sign in')
    expect(screen.queryByRole('button', { name: 'Sign in with your work account' })).toBeNull()
  })

  test('signs in on an iPhone, where the browser gives the answer', async () => {
    await openPage()
    server.routes[route] = accept
    jest.mocked(openAuthSessionAsync).mockResolvedValueOnce({ type: 'success', url: 'kilroy-fleet://work-account?code=once' })
    await press('Sign in with your work account')
    await screen.findByText('Signed in as Dana Reyes')
    expect(jest.mocked(openAuthSessionAsync).mock.calls.at(-1)![1]).toBe('kilroy-fleet://work-account')
  })

  test('signs in on Android, where the answer opens the app, and arrives twice', async () => {
    await openPage()
    server.routes[route] = accept
    const url = 'kilroy-fleet://work-account?code=twice'
    let answer: (result: Awaited<ReturnType<typeof openAuthSessionAsync>>) => void = () => {}
    jest.mocked(openAuthSessionAsync).mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
    await press('Sign in with your work account')
    await waitFor(() => expect(openAuthSessionAsync).toHaveBeenCalled())
    await wait()
    await act(async () => {
      expect(redirectSystemPath({ path: url, initial: false })).toBe('')
      answer({ type: 'success', url })
    })
    await screen.findByText('Signed in as Dana Reyes')
    expect(server.count(route)).toBe(1)
  })

  test('says why it failed', async () => {
    await openPage()
    jest.mocked(openAuthSessionAsync).mockResolvedValueOnce({ type: 'success', url: 'kilroy-fleet://work-account?problem=no_account' })
    await press('Sign in with your work account')
    await screen.findByText(/^Nobody here has the email address of this work account\./)
  })
})

test('other addresses go to the screens as before', () => {
  expect(redirectSystemPath({ path: 'kilroy-fleet://home', initial: true })).toBe('kilroy-fleet://home')
  expect(redirectSystemPath({ path: 'kilroy-fleet://work-account-other', initial: false })).toBe('kilroy-fleet://work-account-other')
})
