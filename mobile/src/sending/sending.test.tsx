// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react-native'
import { shareAsync } from 'expo-sharing'
import { renderRouter } from 'expo-router/testing-library'
import type { InspectionRecord } from '../../api/client.gen'
import { FleetDatabase } from '../fleet/database'
import { FakeServer, json, kilroyUrl, tagText, walkaroundFleet } from '../test/server'
import { text } from '../text'
import { loadOutbox } from './outbox'

const mockCameras: { onBarcodeScanned?: (event: { data: string }) => void }[] = []
jest.mock('expo-camera', () => {
  const { useEffect } = jest.requireActual<typeof import('react')>('react')
  return {
    CameraView: ({ onBarcodeScanned }: (typeof mockCameras)[number]) => {
      useEffect(() => {
        const camera = { onBarcodeScanned }
        mockCameras.push(camera)
        return () => void mockCameras.splice(mockCameras.indexOf(camera), 1)
      })
      return null
    },
    useCameraPermissions: () => [{ granted: true, canAskAgain: true }, jest.fn(), jest.fn()],
  }
})

jest.mock('../photos/photos', () => ({
  photoFile: (id: string) => ({ uri: `file:///photos/${id}.jpg`, exists: false }),
  deletePhotoFile: jest.fn(),
}))

jest.mock('expo-sharing', () => ({ shareAsync: jest.fn(async () => {}) }))
const mockWritten = new Map<string, string>()
jest.mock('expo-file-system', () => ({
  Paths: { document: 'document', cache: 'cache' },
  File: jest.fn((folder: string, name: string) => ({
    uri: `file:///${folder}/${name}`,
    exists: true,
    create: () => {},
    write: async (content: string) => void mockWritten.set(`file:///${folder}/${name}`, content),
  })),
}))

// These tests walk through many screens, which takes a while on a busy computer.
jest.setTimeout(20_000)

let server: FakeServer
beforeEach(() => {
  server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
  mockCameras.length = 0
  mockWritten.clear()
})

const button = (name: string | RegExp) => screen.findByRole('button', { name })
const press = async (name: string | RegExp) => fireEvent.press(await button(name))
const answer = async (name: string) => fireEvent.press(await screen.findByRole('radio', { name }))
const type = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)
const openApp = () => renderRouter('./src/app', { initialUrl: '/' })

async function signIn() {
  await openApp()
  await type('Server address', 'kilroy.example.com')
  await press('Connect')
  await press('Yes, connect')
  await type('Email address', 'dana@example.com')
  await type('Password', 'correct horse')
  await press('Sign in')
  await button('Start an inspection')
}

async function scan(raw: string) {
  await waitFor(() => expect(mockCameras).toHaveLength(1))
  await act(async () => mockCameras[0].onBarcodeScanned!({ data: raw }))
}

async function goOffline() {
  server.online = false
  await press('Connected. Nothing is waiting to be sent.')
  await button('No connection to the server. Nothing is waiting to be sent.')
}

/** The pre-trip of T-1, ready to review. Its front is not scanned, and its lights have a defect. */
async function fillInTractor() {
  await press('Start an inspection')
  await press('T-1, No open defects')
  await press('Start Pre-trip')
  await press('Start the inspection')
  expect(await screen.findByText(text('walkaround.not_ready'))).toBeTruthy()
  await press('Cab, Not done')
  await answer('Papers: OK')
  await press('Back to the zones')
  await press('Front, Not done')
  await press("Can't scan")
  await press('The tag is missing')
  await press('Continue without a photo')
  await answer('Lights: Defect')
  await type('What is wrong with Lights?', 'Left low beam is out')
  await answer('Glass: OK')
  await press('Back to the zones')
  await button('Front, Done, 1 defect')
}

async function addTrailer(unit: string, tag: string) {
  await press('Add a trailer')
  await press(`${unit}, No open defects`)
  await press('Add to this walkaround')
  await press('Add the trailer')
  await press('Nose, Not done')
  await scan(tag)
  await answer('Hoses: OK')
  await press('Back to the zones')
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Nose, Not done' })).toBeNull())
}

const outbox = async () => loadOutbox(await FleetDatabase.open(kilroyUrl), null)

test('a tractor and two trailers are signed offline with one tap, saved, and sent later as three inspections', async () => {
  await signIn()
  await goOffline()
  await fillInTractor()
  await addTrailer('T-3', tagText('e'))
  await addTrailer('T-4', tagText('z'))
  await press('Review and sign')

  expect(await screen.findByText('Safety-critical\nFront, Lights: Left low beam is out')).toBeTruthy()
  expect(screen.getByText('Front is unverified. The tag is missing.')).toBeTruthy()
  expect(screen.getByText(text('review.unknown_tag', { zone: 'Nose' }))).toBeTruthy()
  expect(screen.getAllByText('You reported no defects.')).toHaveLength(2)
  const statement = text('review.statement', { type: 'Pre-trip', units: 'T-1, T-3, T-4' })
  expect(screen.getByText(statement)).toBeTruthy()

  await press('Sign and submit')
  expect(await screen.findByText(text('sending.saved'))).toBeTruthy()
  expect(screen.getAllByText('Waiting to be sent')).toHaveLength(3)
  const items = await outbox()
  expect(items.map(({ unitNumber }) => unitNumber)).toEqual(['T-1', 'T-3', 'T-4'])
  expect(items.map(({ record }) => (record as InspectionRecord).signature.statement)).toEqual([statement, statement, statement])
  expect(server.inspections.size).toBe(0)

  await press('Back to the first screen')
  server.online = true
  await press('No connection to the server. 3 items are waiting to be sent.')
  await button('Connected. Nothing is waiting to be sent.')
  expect(server.inspections.size).toBe(3)
  expect(screen.queryByRole('button', { name: /^Continue/ })).toBeNull()
  await press('Signed inspections')
  expect(await screen.findAllByText(/^Sent: /)).toHaveLength(3)
})

test('a defect without its photo is signed with the reason, and not without it', async () => {
  await signIn()
  await fillInTractor()
  await press('Front, Done, 1 defect')
  await answer('Glass: Defect')
  await type('What is wrong with Glass?', 'Cracked')
  await press('Back to the zones')
  await button('Front, Not done, 2 defects')
  expect(screen.queryByRole('button', { name: 'Review and sign' })).toBeNull()

  await press('Front, Not done, 2 defects')
  await press("I can't take a photo of Glass")
  await answer('Glass, no photo: The camera does not work')
  await press('Back to the zones')
  await button('Front, Done, 2 defects')
  await press('Review and sign')
  expect(await screen.findByText('Safety-critical\nFront, Glass: Cracked\nNo photo. The camera does not work.')).toBeTruthy()
  // Nobody needs a photo of the lights, so there is no reason to give.
  expect(screen.getByText('Safety-critical\nFront, Lights: Left low beam is out')).toBeTruthy()
  await press('Sign and submit')
  expect(await screen.findByText(text('sending.all_sent'))).toBeTruthy()
  const [{ record }] = await outbox()
  const defects = (record as InspectionRecord).answers.flatMap(({ defect }) => defect ?? [])
  const sent = Object.fromEntries(defects.map(({ note, photo_ids, no_photo_reason }) => [note, JSON.stringify({ photo_ids, no_photo_reason })]))
  expect(sent).toEqual({ 'Left low beam is out': '{"photo_ids":[]}', Cracked: '{"photo_ids":[],"no_photo_reason":"camera_broken"}' })
})

test('with a connection, it says when the server has everything', async () => {
  await signIn()
  await fillInTractor()
  await press('Review and sign')
  await press('Sign and submit')
  expect(await screen.findByText(text('sending.all_sent'))).toBeTruthy()
  expect(server.inspections.size).toBe(1)
})

test('says so when the signature cannot be saved, and loses nothing', async () => {
  await signIn()
  await fillInTractor()
  await press('Review and sign')
  await button('Sign and submit')
  const change = jest.spyOn(FleetDatabase.prototype, 'change').mockRejectedValueOnce(new Error('full'))
  await press('Sign and submit')
  expect(await screen.findByText(text('answer.not_saved'))).toBeTruthy()
  change.mockRestore()
  await press('Sign and submit')
  expect(await screen.findByText(text('sending.all_sent'))).toBeTruthy()
})

test('the app was closed right after signing: the walkaround says that it is signed', async () => {
  await signIn()
  await goOffline()
  await fillInTractor()
  await act(async () => void (await jest.advanceTimersByTimeAsync(20)))
  const database = await FleetDatabase.open(kilroyUrl)
  const { screens } = (await database.db.getFirstAsync<{ screens: string }>('SELECT screens FROM places'))!
  await press('Review and sign')
  await press('Sign and submit')
  await screen.findByText(text('sending.saved'))
  await act(async () => void (await jest.advanceTimersByTimeAsync(20)))
  await screen.unmount()
  await database.db.runAsync('UPDATE places SET screens = ?', screens)
  await openApp()
  expect(await screen.findByText(text('walkaround.signed'))).toBeTruthy()
  await press('Signed inspections')
  expect(await screen.findByText(text('sending.saved'))).toBeTruthy()
})

test('a refused inspection shows why, and can be shared with an admin and sent again', async () => {
  const save = server.routes['PUT /api/v1/inspections/{id}']
  server.routes['PUT /api/v1/inspections/{id}'] = () =>
    json(404, { title: 'Not found', status: 404, code: 'not_found', detail: 'there is no vehicle with this ID' })
  await signIn()
  await fillInTractor()
  await addTrailer('T-3', tagText('e'))
  await press('Review and sign')
  await press('Sign and submit')
  expect(await screen.findAllByText(text('refused.not_found'))).toHaveLength(2)
  expect(screen.getAllByText('Needs attention')).toHaveLength(2)

  await press('Share a report about T-3')
  await waitFor(() => expect(shareAsync).toHaveBeenCalledTimes(1))
  const [uri] = jest.mocked(shareAsync).mock.calls[0]
  const report = mockWritten.get(uri)!
  expect(JSON.parse(report)).toMatchObject({
    server: kilroyUrl,
    unit_number: 'T-3',
    refusal: { status: 404, code: 'not_found', detail: 'there is no vehicle with this ID' },
    record: { vehicle_id: 'vehicle-3', scans: [{ method: 'qr', raw_length: tagText('e').length }] },
  })
  // Neither a way into the account, nor enough to print a tag again.
  expect(report).not.toMatch(/access-\d|refresh-\d|\/t\//)

  server.routes['PUT /api/v1/inspections/{id}'] = save
  for (const unit of ['T-1', 'T-3']) {
    await press(`Try to send ${unit} again`)
    await waitFor(() => expect(screen.queryByRole('button', { name: `Try to send ${unit} again` })).toBeNull())
  }
  expect(await screen.findByText(text('sending.all_sent'))).toBeTruthy()
})

test('the first screen says when something needs attention', async () => {
  server.routes['PUT /api/v1/inspections/{id}'] = () => json(403, { title: 'No', status: 403, code: 'forbidden' })
  await signIn()
  await fillInTractor()
  await press('Review and sign')
  await press('Sign and submit')
  await screen.findByText(text('refused.forbidden'))
  await press('Back to the first screen')
  expect(await screen.findByText(text('home.attention_one'))).toBeTruthy()
  const status = await button(/1 item needs attention\./)
  expect(within(status).getByText(/^Connected\./)).toBeTruthy()
})
