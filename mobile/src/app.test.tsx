// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen, waitFor } from '@testing-library/react-native'
import { renderRouter, testRouter } from 'expo-router/testing-library'
import { defaultDatabaseDirectory, openDatabaseAsync } from 'expo-sqlite'
import { Alert, AppState } from 'react-native'
import { excludeFolder } from '../modules/backup-exclusion'
import { failureOf } from '../modules/server-check'
import { FleetDatabase } from './fleet/database'
import { text } from './text'
import en from './text/en.json'
import { changes, defect, FakeServer, hold, json, kilroyUrl, meta, refuse, vehicle } from './test/server'

let mockOnCode: ((event: { data: string }) => void) | undefined
let mockPermission = { granted: true, canAskAgain: true }
const mockReadPermission = jest.fn()
jest.mock('expo-camera', () => ({
  CameraView: ({ onBarcodeScanned }: { onBarcodeScanned: typeof mockOnCode }) => {
    mockOnCode = onBarcodeScanned
    return null
  },
  useCameraPermissions: () => [mockPermission, jest.fn(), mockReadPermission],
}))

let mockPull: () => void
jest.mock('react-native/Libraries/Components/RefreshControl/RefreshControl', () => ({
  __esModule: true,
  default: ({ onRefresh }: { onRefresh: () => void }) => {
    mockPull = onRefresh
    return null
  },
}))

let server: FakeServer
beforeEach(() => {
  server = new FakeServer()
  mockPermission = { granted: true, canAskAgain: true }
})

const openApp = (initialUrl = '/') => renderRouter('./src/app', { initialUrl })
const button = (name: string) => screen.findByRole('button', { name })
const press = async (name: string) => fireEvent.press(await button(name))
const fill = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)

async function connectTo(address: string) {
  await fill('Server address', address)
  await press('Connect')
}

async function enroll() {
  await openApp()
  await connectTo('kilroy.example.com')
  await press('Yes, connect')
  await button('Sign in')
}

async function signIn(password = 'correct horse') {
  await fill('Email address', 'dana@example.com')
  await fill('Password', password)
  await press('Sign in')
}

async function openHome() {
  await enroll()
  await signIn()
  await screen.findByText('Signed in as Dana Reyes')
}

/** Puts signed inspections in the queue, which the server fails to take. */
async function addUnsent(count: number) {
  server.routes['PUT /api/v1/inspections/{id}'] = () => refuse(500, 'internal')
  const { db } = await FleetDatabase.open(kilroyUrl)
  for (let i = 0; i < count; i++) {
    await db.runAsync(
      `INSERT INTO submissions (id, user_id, walkaround_id, inspection_type, unit_number, signed_at, record)
      VALUES (?, '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3', 'walkaround', 'pre_trip', 'T-1', '2026-12-28T06:00:00Z', '{"answers":[]}')`,
      `inspection-${i}`,
    )
  }
}

test('connects by address, confirms the organization, signs in and signs out', async () => {
  await openApp()
  await connectTo('kilroy.example.com')
  expect(await screen.findByText(`Example Freight\n${kilroyUrl}`)).toBeTruthy()
  await press('Yes, connect')
  await signIn()
  expect(await screen.findByText('Signed in as Dana Reyes')).toBeTruthy()
  await press('Sign out')
  expect(await button('Sign in')).toBeTruthy()
})

test('every start keeps the databases and the photos out of iPhone backups', async () => {
  jest.mocked(excludeFolder).mockClear()
  await openApp()
  await button('Connect')
  expect(jest.mocked(excludeFolder).mock.calls).toEqual([[defaultDatabaseDirectory], ['file:///app/Documents/photos']])
  // No other folder is given, so this is where the databases are.
  await FleetDatabase.open(kilroyUrl)
  expect(openDatabaseAsync).toHaveBeenCalled()
  expect(jest.mocked(openDatabaseAsync).mock.calls.every(([, , folder]) => folder === undefined)).toBe(true)
})

test('opens even if a folder cannot be kept out of backups, and still tries the other one', async () => {
  jest.mocked(excludeFolder).mockClear()
  jest.mocked(excludeFolder).mockImplementationOnce(() => {
    throw new Error('The phone is full')
  })
  await openHome()
  expect(excludeFolder).toHaveBeenLastCalledWith('file:///app/Documents/photos')
})

test('each connection problem has its own message', async () => {
  const problems: [string, () => void][] = [
    ['connect_problem.not_found', () => jest.mocked(failureOf).mockResolvedValueOnce('not_found')],
    ['connect_problem.unreachable', () => jest.mocked(failureOf).mockResolvedValueOnce('unreachable')],
    ['connect_problem.certificate_expired', () => jest.mocked(failureOf).mockResolvedValueOnce('certificate_expired')],
    ['connect_problem.certificate_invalid', () => jest.mocked(failureOf).mockResolvedValueOnce('certificate_invalid')],
    ['connect_problem.not_kilroy', () => (server.routes['GET /api/v1/meta'] = () => new Response('<html>'))],
    ['connect_problem.not_kilroy', () => (server.routes['GET /api/v1/meta'] = () => json(200, { name: 'other' }))],
    ['connect_problem.not_kilroy', () => (server.routes['GET /api/v1/meta'] = () => json(404, {}))],
    ['connect_problem.server_error', () => (server.routes['GET /api/v1/meta'] = () => new Response('', { status: 502 }))],
    [
      'connect_problem.not_set_up',
      () => (server.routes['GET /api/v1/meta'] = () => json(200, { ...meta, organization_name: '' })),
    ],
  ]
  await openApp()
  const seen = new Set<string>()
  for (const [key, prepare] of problems) {
    server.online = !/not_found|unreachable|certificate/.test(key)
    prepare()
    await connectTo('kilroy.example.com')
    const message = text(key as Parameters<typeof text>[0])
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(message))
    seen.add(message)
  }
  expect(seen.size).toBe(7)
  await connectTo('not an address')
  await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(text('connect_problem.bad_address')))
})

test('connects by enrollment code, and refuses other codes', async () => {
  await openApp()
  await press('Scan the QR code')
  await waitFor(() => expect(mockOnCode).toBeDefined())
  await act(async () => mockOnCode!({ data: `${kilroyUrl}/t/abcdefgh` }))
  expect(await screen.findByText(text('scan.not_enrollment'))).toBeTruthy()
  await press('Scan again')
  await act(async () => {
    mockOnCode!({ data: kilroyUrl })
    mockOnCode!({ data: kilroyUrl })
  })
  expect(await button('Yes, connect')).toBeTruthy()
  expect(server.count('GET /api/v1/meta')).toBe(1)
})

test('going back while a code is checked stays on the first screen', async () => {
  const answers: ((response: Response) => void)[] = []
  server.routes['GET /api/v1/meta'] = () => new Promise((resolve) => answers.push(resolve))
  await openApp()
  await press('Scan the QR code')
  await waitFor(() => expect(mockOnCode).toBeDefined())
  await act(async () => mockOnCode!({ data: kilroyUrl }))
  await testRouter.back('/connect')
  await act(async () => answers[0](json(200, meta)))
  expect(await button('Connect')).toBeTruthy()
  expect(screen.queryByText('Is this your fleet?')).toBeNull()
})

test('offers the settings when the camera is blocked, and looks again afterwards', async () => {
  const listen = jest.spyOn(AppState, 'addEventListener')
  mockPermission = { granted: false, canAskAgain: false }
  await openApp()
  await press('Scan the QR code')
  expect(await button('Open settings')).toBeTruthy()
  await act(async () => listen.mock.calls.forEach(([, listener]) => (listener as (state: string) => void)('active')))
  expect(mockReadPermission).toHaveBeenCalled()
})

test('sign-in problems have plain messages', async () => {
  await enroll()
  await signIn('wrong')
  expect(await screen.findByText(text('sign_in.wrong'))).toBeTruthy()

  server.routes['POST /api/v1/app-session'] = () => refuse(429, 'too_many_attempts', { 'Retry-After': '130' })
  await press('Sign in')
  expect(await screen.findByText('Too many attempts. Try again in 3 minutes.')).toBeTruthy()

  server.online = false
  await press('Sign in')
  expect(await screen.findByText(text('sign_in.no_connection'))).toBeTruthy()
})

describe('with unsent work', () => {
  const alertButton = (alert: jest.SpyInstance, name: string) =>
    (alert.mock.calls[0][2] as { text: string; onPress?: () => void }[]).find((one) => one.text === name)!

  test('signing out warns the driver first', async () => {
    await addUnsent(2)
    const alert = jest.spyOn(Alert, 'alert').mockImplementation(() => {})
    await openHome()
    await button('2 items are waiting to be sent.')
    await press('Sign out')
    await waitFor(() => expect(alert).toHaveBeenCalledTimes(1))
    expect(alert.mock.calls[0][1]).toMatch(/^2 items have not been sent\. .* stay on this phone/)
    expect(alertButton(alert, 'Cancel').onPress).toBeUndefined()
    expect(screen.getByText('Signed in as Dana Reyes')).toBeTruthy()

    await act(async () => alertButton(alert, 'Sign out anyway').onPress!())
    expect(await button('Sign in')).toBeTruthy()
  })

  test('changing the server warns the driver first', async () => {
    await addUnsent(1)
    const alert = jest.spyOn(Alert, 'alert').mockImplementation(() => {})
    await enroll()
    await button('1 item is waiting to be sent.')
    await press('Use a different server')
    await waitFor(() => expect(alert).toHaveBeenCalledTimes(1))
    expect(alert.mock.calls[0][1]).toMatch(/^1 item has not been sent to Example Freight\./)
    await act(async () => alertButton(alert, 'Change server anyway').onPress!())
    expect(await button('Connect')).toBeTruthy()
  })
})

test('signing out without unsent work does not warn', async () => {
  const alert = jest.spyOn(Alert, 'alert').mockImplementation(() => {})
  await openHome()
  await press('Sign out')
  expect(await button('Sign in')).toBeTruthy()
  expect(alert).not.toHaveBeenCalled()
})

test('the indicator shows the connection and the unsent work', async () => {
  await addUnsent(3)
  await openHome()
  server.online = false
  await press('3 items are waiting to be sent.')
  server.online = true
  await press('No connection to the server. 3 items are waiting to be sent.')
  expect(await button('3 items are waiting to be sent.')).toBeTruthy()
})

describe('the fleet on the phone', () => {
  const syncRoute = 'GET /api/v1/sync/reference'

  test('shows how many vehicles there are and when they were updated', async () => {
    await openHome()
    const shown = await screen.findByText(/^2 vehicles are on this phone\.\s+Last updated: /)
    expect(shown).toHaveTextContent(new RegExp(String(new Date().getFullYear())))
  })

  test('pulling the page down updates it, and says so if that fails', async () => {
    await openHome()
    await screen.findByText(/^2 vehicles/)
    server.routes[syncRoute] = () => json(200, changes('2', { removed_ids: ['vehicle-1'] }))
    const pull = () => act(async () => mockPull())
    await pull()
    expect(await screen.findByText(/^1 vehicle is on this phone/)).toBeTruthy()

    server.routes[syncRoute] = () => refuse(500, 'internal')
    await pull()
    expect(await screen.findByText(text('fleet.failed'))).toBeTruthy()
    expect(screen.getByText(/^1 vehicle is on this phone/)).toBeTruthy()
  })

  test('returning to the app updates it', async () => {
    const listen = jest.spyOn(AppState, 'addEventListener')
    await openHome()
    await screen.findByText(/^2 vehicles/)
    server.routes[syncRoute] = () => json(200, changes('2', { vehicles: [vehicle(3)] }))
    await act(async () => listen.mock.calls.forEach(([, listener]) => (listener as (state: string) => void)('active')))
    expect(await screen.findByText(/^3 vehicles/)).toBeTruthy()
  })

  test('is there without a connection, and says so when it never arrived', async () => {
    server.routes[syncRoute] = () => refuse(500, 'internal')
    await openHome()
    expect(await screen.findByText(text('fleet.none'))).toBeTruthy()
  })
})

describe('the status of a vehicle', () => {
  const syncRoute = 'GET /api/v1/sync/reference'
  const show = (...vehicles: ReturnType<typeof vehicle>[]) => {
    server.routes[syncRoute] = () => json(200, changes('1', { reset: true, vehicles }))
  }
  const openVehicle = async (name: string) => {
    await press('Show vehicles')
    await press(name)
  }

  test('is in the list, which can be searched', async () => {
    show(vehicle(1), vehicle(2, { vehicle_status: 'open_defects', pending_defects: [defect('d-1', 'minor')] }))
    await openHome()
    await press('Show vehicles')
    expect(await button('T-1, No open defects')).toBeTruthy()
    await fill('Search by unit number', ' t-2')
    await waitFor(() => expect(screen.queryByRole('button', { name: /^T-1/ })).toBeNull())
    await press('T-2, Open defects')
    expect(await screen.findByText(/^Minor\s+Front, Lights: Note of d-1$/)).toBeTruthy()
    expect(screen.getByText(/^Fleet data last updated: .*\. Later changes are not shown\.$/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'I have read this' })).toBeNull()
  })

  test('a notice covers the screen for a held vehicle, with every reason and the age of the data', async () => {
    show(vehicle(1, { vehicle_status: 'do_not_operate', hold, pending_defects: [defect('d-1'), defect('d-2', 'minor')] }))
    await openHome()
    await openVehicle('T-1, Do not operate')
    await button('I have read this')
    expect(screen.getAllByText('A manager placed a hold: Insurance claim')).toHaveLength(2) // the page has it too
    expect(screen.getByText('Front, Lights: Note of d-1')).toBeTruthy()
    expect(screen.queryByText('Front, Lights: Note of d-2')).toBeNull() // no reason to stop
    expect(screen.getAllByText(/^Fleet data last updated: /)).toHaveLength(2)
    expect(screen.getByText(text('do_not_operate.inspect'))).toBeTruthy()
    await press('I have read this')
    await waitFor(() => expect(screen.queryByRole('button', { name: 'I have read this' })).toBeNull())

    // Another reason brings it back.
    show(vehicle(1, { vehicle_status: 'do_not_operate', hold, pending_defects: [defect('d-1'), defect('d-3')] }))
    await act(async () => mockPull())
    expect(await button('I have read this')).toBeTruthy()
    expect(screen.getByText('Front, Lights: Note of d-3')).toBeTruthy()
    await press('I have read this')

    // So does one that went away and came back, such as a reopened defect.
    show(vehicle(1))
    await act(async () => mockPull())
    expect(await screen.findByText('No open defects')).toBeTruthy()
    show(vehicle(1, { vehicle_status: 'do_not_operate', pending_defects: [defect('d-3')] }))
    await act(async () => mockPull())
    expect(await button('I have read this')).toBeTruthy()
  })

  test('counts a defect that was just reported, without a connection', async () => {
    await openHome()
    await screen.findByText(/^2 vehicles/)
    server.online = false
    await screen.unmount()
    const database = await FleetDatabase.open(kilroyUrl)
    await database.saveReport({
      id: 'd-1',
      vehicle_id: 'vehicle-1',
      component_id: 'component-1',
      zone_name: 'Front',
      component_name: 'Lights',
      severity: 'safety',
      note: 'Left low beam is out',
    })
    await openApp()
    await openVehicle('T-1, Do not operate')
    await button('I have read this')
    expect(screen.getByText('Front, Lights: Left low beam is out')).toBeTruthy()
    expect(screen.getAllByText(/^Fleet data last updated: /)).toHaveLength(2)
    await press('I have read this')
    expect(await screen.findByText(/Reported on this phone\./)).toBeTruthy()
  })
})

test('no text says that a vehicle is safe or compliant', () => {
  expect(JSON.stringify(en)).not.toMatch(/\b(safe|compliant|roadworthy)\b/i)
})

test('says so when the server ended the session', async () => {
  await openHome()
  server.signedOut = true
  await screen.unmount()
  await openApp()
  expect(await screen.findByText(text('sign_in.again'))).toBeTruthy()
  expect(screen.getByLabelText('Email address')).toHaveProp('value', 'dana@example.com')
})

test('opens without a connection when signed in', async () => {
  await openHome()
  server.online = false
  await screen.unmount()
  await openApp()
  expect(await button('No connection to the server. Nothing is waiting to be sent.')).toBeTruthy()
  expect(screen.getByText('Signed in as Dana Reyes')).toBeTruthy()
})

describe('when the server needs a newer app', () => {
  const requireVersion = (minimum_app_version: string) => {
    server.routes['GET /api/v1/meta'] = () => json(200, { ...meta, minimum_app_version })
  }

  test('a signed-in driver is asked to update, and stays signed in', async () => {
    await openHome()
    requireVersion('99.0.0')
    await press('Connected. Nothing is waiting to be sent.')
    expect(await screen.findByText('Please update the app')).toBeTruthy()
    requireVersion('0.0.0')
    await press('Check again')
    expect(await screen.findByText('Signed in as Dana Reyes')).toBeTruthy()
  })

  test('a new driver can go back to another server', async () => {
    requireVersion('99.0.0')
    await openApp()
    await connectTo('kilroy.example.com')
    expect(await screen.findByText('Please update the app')).toBeTruthy()
    await press('Use a different server')
    expect(await button('Connect')).toBeTruthy()
  })
})

test.each(['/home', '/sign-in', '/no/such/screen', '/confirm?url=https://evil.example.com'])('a link to %s cannot skip enrollment', async (link) => {
  await openApp(link)
  expect(await button('Connect')).toBeTruthy()
})
