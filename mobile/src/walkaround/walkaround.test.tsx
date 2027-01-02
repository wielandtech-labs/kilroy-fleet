// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react-native'
import { renderRouter, testRouter } from 'expo-router/testing-library'
import type { Ref } from 'react'
import { Alert } from 'react-native'
import { FleetDatabase } from '../fleet/database'
import { Fleet } from '../fleet/fleet'
import { savePhoto } from '../photos/photos'
import { hold, changes, FakeServer, json, kilroyUrl, tagText, vehicle, walkaroundFleet } from '../test/server'
import { text } from '../text'
import { loadInspection, loadWalkarounds } from './walkaround'

const dana = '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3'

const mockCameras: { onBarcodeScanned?: (event: { data: string }) => void }[] = []
let mockPermission = { granted: true, canAskAgain: true }
let mockBroken = false
const mockTake = jest.fn(async () => ({ uri: 'file:///camera.jpg' }))
interface MockCamera {
  ref?: Ref<{ takePictureAsync: typeof mockTake }>
  onBarcodeScanned?: (event: { data: string }) => void
  onCameraReady?: () => void
  onMountError?: () => void
}
jest.mock('expo-camera', () => {
  const { useEffect, useImperativeHandle } = jest.requireActual<typeof import('react')>('react')
  return {
    CameraView: ({ ref, onBarcodeScanned, onCameraReady, onMountError }: MockCamera) => {
      useImperativeHandle(ref, () => ({ takePictureAsync: mockTake }))
      useEffect(() => {
        const camera = { onBarcodeScanned }
        mockCameras.push(camera)
        if (mockBroken) onMountError?.()
        else onCameraReady?.()
        return () => void mockCameras.splice(mockCameras.indexOf(camera), 1)
      })
      return null
    },
    useCameraPermissions: () => [mockPermission, jest.fn(), jest.fn()],
  }
})

const mockDeleted: string[] = []
jest.mock('../photos/photos', () => ({
  photoFile: (id: string) => ({ uri: `file:///photos/${id}.jpg`, exists: true }),
  deletePhotoFile: (id: string) => mockDeleted.push(id),
  savePhoto: jest.fn(async (id: string) => ({ id, sha256: 'ab'.repeat(32) })),
}))

let server: FakeServer
beforeEach(() => {
  server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
  mockPermission = { granted: true, canAskAgain: true }
  mockBroken = false
  mockCameras.length = 0
  mockDeleted.length = 0
})

const button = (name: string | RegExp) => screen.findByRole('button', { name })
const press = async (name: string | RegExp) => fireEvent.press(await button(name))
const answer = async (name: string) => fireEvent.press(await screen.findByRole('radio', { name }))
const chosen = async (name: string) =>
  waitFor(() => expect(screen.getByRole('radio', { name })).toHaveProp('accessibilityState', { checked: true }))
const type = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)

async function openApp() {
  await renderRouter('./src/app', { initialUrl: '/' })
}

/** Lets the database finish what the driver already saw. */
const settle = () => act(async () => void (await jest.advanceTimersByTimeAsync(20))) // the router's tests stop the clock

/** Stops the app without warning, as a phone does, and opens it again without a connection. */
async function restart() {
  await settle()
  server.online = false
  await screen.unmount()
  await openApp()
}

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
  // The camera reports a code many times.
  await act(async () => {
    const { onBarcodeScanned } = mockCameras[0]
    onBarcodeScanned!({ data: raw })
    onBarcodeScanned!({ data: raw })
  })
}

async function startByNumber(unit = 'T-1', start = 'Start Pre-trip') {
  await press('Start an inspection')
  await press(`${unit}, No open defects`)
  await press(start)
  if (start === 'Start Pre-trip') await press('Start the inspection')
}

async function startByScan(raw: string, start = 'Start Pre-trip') {
  await press('Start an inspection')
  await press('Scan a tag on the vehicle')
  await scan(raw)
  await press(start)
  if (start === 'Start Pre-trip') await press('Start the inspection')
}

/** What is saved, with a second look at the files. */
async function saved() {
  const database = await FleetDatabase.open(kilroyUrl)
  const rows = await database.db.getAllAsync<{ id: string }>('SELECT id FROM inspections ORDER BY rowid')
  return Promise.all(rows.map(async ({ id }) => (await loadInspection(database, dana, id))!))
}

describe('starting', () => {
  test('by a tag records its zone, and offers the inspections of the vehicle type', async () => {
    await signIn()
    await press('Start an inspection')
    await press('Scan a tag on the vehicle')
    await scan(tagText('b'))
    expect(await button('Start Post-trip')).toBeTruthy()
    expect(screen.getByText('Tractor, North')).toBeTruthy()
    expect(screen.getByText(text('begin.not_ready', { type: 'Pre-shift' }))).toBeTruthy()
    await press('Start Pre-trip')
    await press('Start the inspection')
    await press('Front, Not done')
    expect(await screen.findByRole('radio', { name: 'Lights: OK' })).toBeTruthy()
    const [inspection] = await saved()
    expect(inspection.scans).toEqual([
      expect.objectContaining({ zoneId: 'front', method: 'qr', raw: tagText('b'), reason: null, tagKnown: true }),
    ])
    expect(inspection.scans[0].id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  })

  test('by a tag in a zone that this inspection does not have records no scan', async () => {
    await signIn()
    await startByScan(tagText('c'))
    await button('Front, Not done')
    expect((await saved())[0].scans).toEqual([])
  })

  test('by unit number', async () => {
    await signIn()
    await press('Start an inspection')
    await type('Search by unit number', 't-2')
    await waitFor(() => expect(screen.queryByRole('button', { name: /^T-1/ })).toBeNull())
    await press('T-2, No open defects')
    await press('Start Post-trip')
    expect(await button('Rear, Not done')).toBeTruthy()
    expect((await saved())[0].scans).toEqual([])
  })

  test('says what is wrong with a code that does not lead to a vehicle', async () => {
    await signIn()
    await press('Start an inspection')
    await press('Scan a tag on the vehicle')
    for (const [raw, message] of [
      ['https://example.com/menu', text('tag.not_a_tag')],
      [tagText('z'), text('tag.unknown')],
      [tagText('f'), text('tag.vehicle_gone')],
    ]) {
      await scan(raw)
      expect(await screen.findByText(message)).toBeTruthy()
      await press('Scan again')
    }
  })

  test('shows the notice for a vehicle that must not be operated, and still starts', async () => {
    server.routes['GET /api/v1/sync/reference'] = () =>
      json(200, { ...walkaroundFleet, vehicles: [vehicle(1, { vehicle_status: 'do_not_operate', hold })] })
    await signIn()
    await press('Start an inspection')
    await press('T-1, Do not operate')
    await press('I have read this')
    await press('Start Pre-trip')
    await press('Start the inspection')
    expect(await button('Front, Not done')).toBeTruthy()
  })
})

describe('trailers', () => {
  test('up to three join a tractor, each with its own inspection', async () => {
    await signIn()
    await startByNumber()
    await press('Add a trailer')
    await press('Scan a tag on the trailer')
    await scan(tagText('e'))
    await press('Add to this walkaround')
    await press('Add the trailer')
    await press('Nose, Not done')
    await answer('Hoses: OK')
    await press('Back to the zones')
    expect(await button('Nose, Done')).toBeTruthy()

    const tryToAdd = async (unit: string) => {
      await press('Add a trailer')
      await press(`${unit}, No open defects`)
    }
    await tryToAdd('T-2')
    expect(await screen.findByText(text('begin.not_trailer', { unit: 'T-2', type: 'Tractor' }))).toBeTruthy()
    await act(async () => testRouter.dismissAll())
    await press('Continue Pre-trip: T-1, T-3')
    await tryToAdd('T-3')
    expect(await screen.findByText(text('begin.already_there'))).toBeTruthy()
    await act(async () => testRouter.dismissAll())
    await press('Continue Pre-trip: T-1, T-3')
    for (const unit of ['T-4', 'T-5']) {
      await tryToAdd(unit)
      await press('Add to this walkaround')
    await press('Add the trailer')
      await button(`Remove ${unit}`)
    }
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Add a trailer' })).toBeNull())
    const inspections = await saved()
    expect(inspections.map((one) => one.vehicle.unit_number)).toEqual(['T-1', 'T-3', 'T-4', 'T-5'])
    expect(new Set(inspections.map((one) => one.walkaroundId)).size).toBe(1)
  })

  test('need a checklist for the same inspection, and a trailer cannot tow', async () => {
    await signIn()
    await startByNumber('T-1', 'Start Post-trip')
    await press('Add a trailer')
    await press('T-3, No open defects')
    expect(await screen.findByText(text('begin.trailer_type', { type: 'Post-trip' }))).toBeTruthy()
    await act(async () => testRouter.dismissAll())
    await startByNumber('T-3')
    await button('Nose, Not done')
    expect(screen.queryByRole('button', { name: 'Add a trailer' })).toBeNull()
  })

  test('go by what the fleet says about the type, and not by its name', async () => {
    const [tractor, trailer] = walkaroundFleet.vehicle_types
    server.routes['GET /api/v1/sync/reference'] = () =>
      json(200, {
        ...walkaroundFleet,
        vehicle_types: [
          { ...tractor, name: 'Bus', can_tow: true },
          { ...trailer, name: 'Truck', can_be_towed: true },
        ],
      })
    await signIn()
    await startByNumber()
    await press('Add a trailer')
    await press('T-3, No open defects')
    expect(await button('Add to this walkaround')).toBeTruthy()
  })
})

describe('scanning a zone', () => {
  test('opens its checklist, and an unknown tag is left to the server', async () => {
    await signIn()
    await startByNumber()
    await press('Front, Not done')
    expect(await button("Can't scan")).toBeTruthy()
    expect(screen.queryByRole('radio')).toBeNull()
    await scan(tagText('z'))
    expect(await screen.findByText(text('zone.unknown_tag'))).toBeTruthy()
    await press('Try to scan again')
    await scan(tagText('b'))
    expect(await screen.findByRole('radio', { name: 'Lights: OK' })).toBeTruthy()
    expect(screen.queryByText(text('zone.unknown_tag'))).toBeNull()
    expect((await saved())[0].scans.map(({ tagKnown }) => tagKnown)).toEqual([false, true])
  })

  test.each([
    ['another zone', 'c', 'T-1, Rear'],
    ['another vehicle', 'd', 'T-2, Front'],
    ['another type of vehicle', 'e', 'T-3, Nose'],
  ])('a tag from %s says which one it is, and records nothing', async (_, letter, where) => {
    await signIn()
    await startByNumber()
    await press('Front, Not done')
    await scan(tagText(letter))
    expect(await screen.findByText(`That tag belongs to ${where}. Nothing was recorded for Front.`)).toBeTruthy()
    expect(screen.queryByRole('radio')).toBeNull()
    expect((await saved())[0].scans).toEqual([])
    await press('Scan again')
    await scan(tagText('b'))
    expect(await screen.findByRole('radio', { name: 'Lights: OK' })).toBeTruthy()
  })

  test.each([
    ['of a retired vehicle', tagText('f'), text('tag.wrong_vehicle_gone', { current: 'Front' })],
    ['that is no tag', 'hello', text('tag.not_a_tag')],
  ])('a code %s records nothing', async (_, raw, message) => {
    await signIn()
    await startByNumber()
    await press('Front, Not done')
    await scan(raw)
    expect(await screen.findByText(message)).toBeTruthy()
    expect((await saved())[0].scans).toEqual([])
  })

  test('is not needed where the template does not ask for it', async () => {
    await signIn()
    await startByNumber()
    await press('Cab, Not done')
    await answer('Papers: Not applicable')
    await press('Back to the zones')
    expect(await button('Cab, Done')).toBeTruthy()
  })
})

describe("the \"Can't scan\" path", () => {
  const cannotScan = async (reason = 'The tag is missing') => {
    await signIn()
    await startByNumber()
    await press('Front, Not done')
    await press("Can't scan")
    await press(reason)
  }

  test('records the reason and a photo from the camera, and opens the checklist', async () => {
    await cannotScan()
    await press('Take the photo')
    expect(await screen.findByLabelText("Photo 1 of the tag's place")).toBeTruthy()
    expect(screen.getByText(/^Not scanned: The tag is missing\./)).toBeTruthy()
    await answer('Lights: OK')
    const [{ scans }] = await saved()
    expect(scans).toEqual([expect.objectContaining({ zoneId: 'front', method: 'none', raw: null, reason: 'tag_missing' })])
    expect(scans[0].photos).toHaveLength(1)

    await press('Scan the tag after all')
    await scan(tagText('b'))
    await waitFor(() => expect(screen.queryByText(/^Not scanned/)).toBeNull())
    expect((await saved())[0].scans.map(({ method }) => method)).toEqual(['none', 'qr'])
  })

  test.each<[string, () => void]>([
    ['the driver takes no photo', () => {}],
    ['the camera is not allowed', () => (mockPermission = { granted: false, canAskAgain: false })],
    ['the camera is broken', () => (mockBroken = true)],
    ['the photo cannot be saved', () => jest.mocked(savePhoto).mockRejectedValueOnce(new Error('full'))],
  ])('opens the checklist when %s', async (name, prepare) => {
    prepare()
    await cannotScan('Something else, such as the camera')
    if (name.includes('saved')) {
      await press('Take the photo')
      expect(await screen.findByText(text('photo.failed'))).toBeTruthy()
    }
    await press('Continue without a photo')
    await answer('Lights: OK')
    await chosen('Lights: OK')
    expect((await saved())[0].scans[0]).toMatchObject({ reason: 'other', photos: [] })
  })
})

describe('answers', () => {
  async function openFront() {
    await signIn()
    await startByScan(tagText('b'))
    await press('Front, Not done')
  }

  test('a defect needs a note, and a photo if the template asks', async () => {
    await openFront()
    await answer('Lights: OK')
    await answer('Glass: Defect')
    expect(await screen.findByText(text('answer.note_needed'))).toBeTruthy()
    expect(screen.getByText(text('answer.photo_needed'))).toBeTruthy()
    await type('What is wrong with Glass?', 'Cracked')
    await press('Take a photo of Glass')
    await waitFor(() => expect(mockCameras).toHaveLength(1))
    await press('Continue without a photo')
    await press('Back to the zones')
    await press('Front, Not done, 1 defect')
    await press('Take a photo of Glass')
    await press('Take the photo')
    expect(await screen.findByLabelText('Photo 1 of Glass')).toBeTruthy()
    await press('Back to the zones')
    expect(await button('Front, Done, 1 defect')).toBeTruthy()
    // It counts for the vehicle at once.
    expect(await screen.findByText('Do not operate')).toBeTruthy()
  })

  test.each<[string, string, () => void]>([
    ['is blocked', 'This app may not use the camera', () => (mockPermission = { granted: false, canAskAgain: false })],
    ['is broken', 'The camera does not work', () => (mockBroken = true)],
  ])('a reason takes the place of a needed photo when the camera %s', async (_, reason, prepare) => {
    await openFront()
    prepare()
    await answer('Lights: OK')
    await answer('Glass: Defect')
    await type('What is wrong with Glass?', 'Cracked')
    await press('Take a photo of Glass')
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Take the photo' })).toBeNull())
    await press('Continue without a photo')
    await press("I can't take a photo of Glass")
    await press('Back to the zones')
    expect(await button('Front, Not done, 1 defect')).toBeTruthy()
    await press('Front, Not done, 1 defect')
    await press("I can't take a photo of Glass")
    await answer(`Glass, no photo: ${reason}`)
    await chosen(`Glass, no photo: ${reason}`)
    expect(screen.queryByText(text('answer.photo_needed'))).toBeNull()
    await restart()
    await chosen(`Glass, no photo: ${reason}`)
    await press('Back to the zones')
    expect(await button('Front, Done, 1 defect')).toBeTruthy()
  })

  test('a photo replaces the reason for having none, for good', async () => {
    await openFront()
    await answer('Glass: Defect')
    await press("I can't take a photo of Glass")
    await answer('Glass, no photo: Something else')
    await chosen('Glass, no photo: Something else')
    await press('Take a photo of Glass')
    await press('Take the photo')
    await screen.findByLabelText('Photo 1 of Glass')
    await waitFor(() => expect(screen.queryByText(text('answer.no_photo_why'))).toBeNull())
    await press('Remove photo 1')
    expect(await screen.findByText(text('answer.photo_needed'))).toBeTruthy()
    expect([...(await saved())[0].answers.values()][0]).toMatchObject({ noPhotoReason: null, photos: [] })
  })

  test('no reason is asked for where the template needs no photo', async () => {
    await openFront()
    await answer('Lights: Defect')
    expect(await button('Take a photo of Lights')).toBeTruthy()
    expect(screen.queryByRole('button', { name: "I can't take a photo of Lights" })).toBeNull()
  })

  test('going back while a photo is saved leaves the driver where they went', async () => {
    let finish = () => {}
    await openFront()
    await answer('Lights: Defect')
    await press('Take a photo of Lights')
    jest.mocked(savePhoto).mockImplementationOnce(
      (id) => new Promise((resolve) => (finish = () => resolve({ id, sha256: 'ab'.repeat(32) }))),
    )
    await press('Take the photo')
    await act(async () => testRouter.back())
    await act(async () => finish())
    expect(await screen.findByLabelText('Photo 1 of Lights')).toBeTruthy()
    expect(screen.getByRole('radio', { name: 'Glass: OK' })).toBeTruthy()
  })

  test('keep the note and photos when the driver changes their mind', async () => {
    await openFront()
    await answer('Lights: Defect')
    await type('What is wrong with Lights?', 'Left one is out')
    await press('Take a photo of Lights')
    await press('Take the photo')
    await screen.findByLabelText('Photo 1 of Lights')
    await answer('Lights: OK')
    await waitFor(() => expect(screen.queryByLabelText('What is wrong with Lights?')).toBeNull())
    const database = await FleetDatabase.open(kilroyUrl)
    expect((await database.vehicle('vehicle-1'))!.reports).toEqual([])
    await answer('Lights: Defect')
    expect(await screen.findByLabelText('What is wrong with Lights?')).toHaveProp('value', 'Left one is out')
    expect(await screen.findByLabelText('Photo 1 of Lights')).toBeTruthy()
    const [lights] = [...(await saved())[0].answers.values()]
    expect((await database.vehicle('vehicle-1'))!.reports).toEqual([
      {
        id: lights.defectId,
        vehicle_id: 'vehicle-1',
        zone_name: 'Front',
        component_id: 'lights',
        component_name: 'Lights',
        severity: 'safety',
        note: 'Left one is out',
      },
    ])

    await press('Remove photo 1')
    await waitFor(() => expect(screen.queryByLabelText('Photo 1 of Lights')).toBeNull())
    expect(mockDeleted).toEqual([lights.photos[0].id])
  })

  test('typing fast keeps the last text', async () => {
    await openFront()
    await answer('Lights: Defect')
    const field = await screen.findByLabelText('What is wrong with Lights?')
    await act(async () => {
      for (const note of ['L', 'Le', 'Lef', 'Left']) field.props.onChangeText(note)
    })
    await settle()
    expect([...(await saved())[0].answers.values()][0].note).toBe('Left')
  })

  test('typing does not get ahead of a slow phone by more than one save', async () => {
    await openFront()
    await answer('Lights: Defect')
    const field = await screen.findByLabelText('What is wrong with Lights?')
    await settle()
    // Every save waits until the test lets it finish.
    const finish: (() => void)[] = []
    const change = FleetDatabase.prototype.change
    jest.spyOn(FleetDatabase.prototype, 'change').mockImplementation(async function (this: FleetDatabase, task) {
      await new Promise<void>((resolve) => finish.push(resolve))
      await change.call(this, task)
    })
    const typeAll = (note: string) =>
      act(async () => {
        for (let end = 1; end <= note.length; end++) field.props.onChangeText(note.slice(0, end))
      })
    await typeAll('L')
    await typeAll('Left one is out')
    for (const saves of [1, 2]) {
      await waitFor(() => expect(finish).toHaveLength(saves))
      await act(async () => finish[saves - 1]())
      await settle()
    }
    expect([...(await saved())[0].answers.values()][0].note).toBe('Left one is out')
    expect(finish).toHaveLength(2)
  })

  test('say so when they cannot be saved', async () => {
    await openFront()
    await screen.findByRole('radio', { name: 'Lights: OK' })
    jest.spyOn(FleetDatabase.prototype, 'change').mockRejectedValueOnce(new Error('full'))
    await answer('Lights: OK')
    expect(await screen.findByText(text('answer.not_saved'))).toBeTruthy()
    await answer('Lights: OK')
    await waitFor(() => expect(screen.queryByText(text('answer.not_saved'))).toBeNull())
  })

  test('a note is saved again after a save that could not start', async () => {
    await openFront()
    await answer('Lights: Defect')
    await screen.findByLabelText('What is wrong with Lights?')
    await settle()
    jest.spyOn(Fleet.prototype, 'write').mockRejectedValueOnce(new Error('closed'))
    await type('What is wrong with Lights?', 'Left')
    expect(await screen.findByText(text('answer.not_saved'))).toBeTruthy()
    await type('What is wrong with Lights?', 'Left one')
    await waitFor(() => expect(screen.queryByText(text('answer.not_saved'))).toBeNull())
    expect([...(await saved())[0].answers.values()][0].note).toBe('Left one')
  })
})

describe('closing and reopening the app', () => {
  test('returns to the same place at every step, with nothing lost', async () => {
    await signIn()
    await press('Start an inspection')
    await type('Search by unit number', 'T-1')
    await restart()
    expect(await screen.findByLabelText('Search by unit number')).toHaveProp('value', 'T-1')

    await press('Scan a tag on the vehicle')
    await screen.findByText(text('tag.start'))
    await restart()
    expect(await screen.findByText(text('tag.start'))).toBeTruthy()
    await scan(tagText('b'))
    await button('Start Pre-trip')
    await restart()
    await press('Start Pre-trip')
    await button('Start the inspection')
    await restart()
    await press('Start the inspection')

    // The scan before the restart still counts.
    await button('Front, Not done')
    await restart()
    await press('Front, Not done')
    await screen.findByRole('radio', { name: 'Lights: OK' })
    await answer('Lights: Defect')
    await type('What is wrong with Lights?', 'Left low beam is out')
    await restart()
    await chosen('Lights: Defect')
    expect(await screen.findByLabelText('What is wrong with Lights?')).toHaveProp('value', 'Left low beam is out')

    await press('Take a photo of Lights')
    await button('Take the photo')
    await restart()
    await press('Take the photo')
    await screen.findByLabelText('Photo 1 of Lights')
    await restart()
    expect(await screen.findByLabelText('Photo 1 of Lights')).toBeTruthy()
    await press('Back to the zones')

    await press('Add a trailer')
    await press('T-3, No open defects')
    await button('Add to this walkaround')
    await restart()
    await press('Add to this walkaround')
    await button('Add the trailer')
    await restart()
    await press('Add the trailer')
    await press('Nose, Not done')
    await button("Can't scan")
    await restart()
    await press("Can't scan")
    await button('The tag is missing')
    await restart()
    await press('The tag is missing')
    await button('Take the photo')
    await restart()
    await press('Take the photo')
    expect(await screen.findByText(/^Not scanned: The tag is missing/)).toBeTruthy()
    await answer('Hoses: OK')
    await chosen('Hoses: OK')
    await restart()
    await chosen('Hoses: OK')
    await press('Back to the zones')
    expect(await button('Nose, Done')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Front, Not done, 1 defect' })).toBeTruthy()
  })

  test('returns to the home screen if the driver went there, and the walkaround waits', async () => {
    await signIn()
    await startByNumber()
    await button('Front, Not done')
    await act(async () => testRouter.dismissAll())
    await button('Start an inspection')
    await restart()
    await press('Continue Pre-trip: T-1')
    expect(await button('Front, Not done')).toBeTruthy()
  })

  test('returns to the same place after the server ended the session', async () => {
    await signIn()
    await startByScan(tagText('b'))
    await press('Front, Not done')
    await answer('Lights: OK')
    await chosen('Lights: OK')
    server.signedOut = true
    await screen.unmount()
    await openApp()
    await screen.findByText(text('sign_in.again'))
    await type('Password', 'correct horse')
    await press('Sign in')
    await chosen('Lights: OK')
  })

  test('an inspection keeps its checklist and vehicle when the fleet changes meanwhile', async () => {
    await signIn()
    await startByScan(tagText('b'))
    await button('Front, Not done')
    server.routes['GET /api/v1/sync/reference'] = () =>
      json(200, changes('2', { removed_ids: ['vehicle-1', 'version-1'] }))
    await settle()
    await screen.unmount()
    await openApp()
    await press('Front, Not done')
    expect(await screen.findByRole('radio', { name: 'Glass: Defect' })).toBeTruthy()
  })
})

describe('deleting', () => {
  const confirm = async (alert: jest.SpyInstance) => {
    const buttons = alert.mock.lastCall[2] as { text: string; onPress?: () => void }[]
    await act(async () => buttons.find((one) => one.text === 'Delete')!.onPress!())
  }

  test('a trailer or the whole inspection asks first, and leaves nothing behind', async () => {
    const alert = jest.spyOn(Alert, 'alert').mockImplementation(() => {})
    await signIn()
    await startByScan(tagText('b'))
    await press('Add a trailer')
    await press('T-3, No open defects')
    await press('Add to this walkaround')
    await press('Add the trailer')
    await press('Remove T-3')
    expect(await button('Nose, Not done')).toBeTruthy()
    await confirm(alert)
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Nose, Not done' })).toBeNull())

    await press('Front, Not done')
    await answer('Lights: Defect')
    await type('What is wrong with Lights?', 'Out')
    await press('Take a photo of Lights')
    await press('Take the photo')
    await press('Back to the zones')
    await press('Delete this inspection')
    await confirm(alert)
    await button('Start an inspection')
    const database = await FleetDatabase.open(kilroyUrl)
    for (const table of ['walkarounds', 'inspections', 'zone_scans', 'answers', 'photos', 'reported_defects', 'starting_scans']) {
      expect([table, await database.db.getAllAsync(`SELECT * FROM ${table}`)]).toEqual([table, []])
    }
    expect(mockDeleted).toHaveLength(1)
  })
})

test('another driver on the same phone does not see the inspection', async () => {
  await signIn()
  await startByNumber()
  await button('Front, Not done')
  const [{ id }] = await saved()
  const database = await FleetDatabase.open(kilroyUrl)
  expect(await loadWalkarounds(database, dana)).toHaveLength(1)
  expect(await loadWalkarounds(database, 'someone-else')).toEqual([])
  expect(await loadInspection(database, 'someone-else', id)).toBeNull()
})

test('zones show their state in words, in the order of the template', async () => {
  await signIn()
  await startByNumber()
  await button('Front, Not done')
  const rows = screen.getAllByRole('button', { name: /Not done$/ })
  expect(rows.map((row) => within(row).getByText(/^(Cab|Front)$/).props.children)).toEqual(['Cab', 'Front'])
})
