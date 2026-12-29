// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen, waitFor } from '@testing-library/react-native'
import { renderRouter, testRouter } from 'expo-router/testing-library'
import type { SyncReference } from '../../api/client.gen'
import { FleetDatabase } from '../fleet/database'
import { itemState, loadOutbox } from '../sending/outbox'
import { signWalkaround, statementFor } from '../sending/sign'
import {
  certification,
  changes,
  defect,
  FakeServer,
  json,
  kilroyUrl,
  lastReport,
  refuse,
  reviewDefect,
  vehicle,
  walkaroundFleet,
} from '../test/server'
import { text } from '../text'
import en from '../text/en.json'
import { loadReview } from './lastReport'
import { loadWalkaround, loadWalkarounds, saveAnswer, saveFailedScan, startWalkaround, type AnswerChange } from './walkaround'

const dana = '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3'

jest.mock('expo-camera', () => ({
  CameraView: () => null,
  useCameraPermissions: () => [{ granted: true, canAskAgain: true }, jest.fn(), jest.fn()],
}))
jest.mock('../photos/photos', () => ({
  photoFile: (id: string) => ({ uri: `file:///photos/${id}.jpg`, exists: true }),
  deletePhotoFile: jest.fn(),
}))

jest.setTimeout(20_000)

let server: FakeServer
beforeEach(() => {
  server = new FakeServer()
})

/** The fleet with other vehicles in place of T-1 and following. */
const fleetWith = (...vehicles: SyncReference['vehicles']): SyncReference => ({
  ...walkaroundFleet,
  vehicles: walkaroundFleet.vehicles.map((one) => vehicles.find(({ id }) => id === one.id) ?? one),
})
const serve = (...vehicles: SyncReference['vehicles']) => {
  server.routes['GET /api/v1/sync/reference'] = () => json(200, fleetWith(...vehicles))
}

describe('on the screen', () => {
  const button = (name: string | RegExp) => screen.findByRole('button', { name })
  const press = async (name: string | RegExp) => fireEvent.press(await button(name))
  const answer = async (name: string) => fireEvent.press(await screen.findByRole('radio', { name }))
  const type = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)
  /** Lets the database and the queue finish. */
  const settle = () => act(async () => void (await jest.advanceTimersByTimeAsync(20)))
  const open = async () => FleetDatabase.open(kilroyUrl)
  const outbox = async () => loadOutbox(await open(), dana)

  async function signIn() {
    await renderRouter('./src/app', { initialUrl: '/' })
    await type('Server address', 'kilroy.example.com')
    await press('Connect')
    await press('Yes, connect')
    await type('Email address', 'dana@example.com')
    await type('Password', 'correct horse')
    await press('Sign in')
    await button('Start an inspection')
  }

  async function goOffline() {
    server.online = false
    await press('Connected. Nothing is waiting to be sent.')
    await button('No connection to the server. Nothing is waiting to be sent.')
  }

  async function choose(unit = 'T-1') {
    await press('Start an inspection')
    await press(new RegExp(`^${unit}, `))
  }

  test('a last report without defects needs no signature', async () => {
    // What someone else certified is shown, but it does not change that.
    serve(vehicle(1, { last_report: lastReport(), unreviewed_defects: [reviewDefect('d-9')] }))
    await signIn()
    await choose()
    await press('Start Pre-trip')
    expect(await screen.findByText(text('last_report.no_defects'))).toBeTruthy()
    expect(screen.getByText(/^Post-trip, Dec/)).toBeTruthy()
    expect(screen.getByText(/Note of d-9/)).toBeTruthy()
    expect(screen.queryByText(text('review.sign_title'))).toBeNull()
    expect(screen.queryByRole('button', { name: 'Sign and start' })).toBeNull()
    await press('Start the inspection')
    await button('Front, Not done')
    expect(await outbox()).toEqual([])
    expect(server.reviews.size).toBe(0)
  })

  test('shows the defects, their certifications and the age of the data, and sends the signed review once there is a connection', async () => {
    const report = {
      ...lastReport(
        reviewDefect('d-1'),
        reviewDefect('d-2', { certification: certification({ kind: 'repair_unnecessary', reason: 'Only dirt' }), revision: 5 }),
        reviewDefect('d-3', { status: 'open', certification: null, revision: 1 }),
        reviewDefect('d-3', { status: 'open', certification: null, revision: 1, note: 'Seen twice' }),
      ),
      amendments: [{ id: 'amendment-1', author_id: 'dora', created_at: '2026-12-27T21:00:00Z', text: 'It was the right one' }],
    }
    const pending = [{ ...defect('d-3'), component_id: 'lights' }, defect('d-5', 'minor')]
    serve(vehicle(1, { vehicle_status: 'do_not_operate', pending_defects: pending, last_report: report, unreviewed_defects: [reviewDefect('d-4', { revision: 7 })] }))
    await signIn()
    await goOffline()
    await choose()
    await press('I have read this')
    await press('Start Pre-trip')

    expect(await screen.findByText('Safety-critical\nFront, Lights: Note of d-1')).toBeTruthy()
    expect(screen.getAllByText(/^Certified as repaired: .*\sSigned text: I certify that/)).toHaveLength(2)
    expect(screen.getByText(/^Certified as not needing a repair: .*\sReason: Only dirt\s/)).toBeTruthy()
    expect(screen.getAllByText(text('last_report.not_certified'))).toHaveLength(2)
    expect(screen.getByText(/^Added later, .*\sIt was the right one$/)).toBeTruthy()
    expect(screen.getByText('Safety-critical\nFront, Lights: Note of d-4')).toBeTruthy()
    expect(screen.getByText('Other open defects')).toBeTruthy()
    expect(screen.getByText('Minor\nFront, Lights: Note of d-5')).toBeTruthy()
    expect(screen.getAllByText(/^Fleet data last updated: /).length).toBeGreaterThan(0)
    const statement = text('last_report.statement', { unit: 'T-1' })
    expect(screen.getByText(statement)).toBeTruthy()

    const { syncedAt } = await (await open()).summary()
    await press('Sign and start')
    await button('Front, Not done')
    const [item] = await outbox()
    expect([item.kind, itemState(item)]).toEqual(['review', 'waiting'])
    expect(server.reviews.size).toBe(0)

    await settle()
    await screen.unmount()
    server.online = true
    await renderRouter('./src/app', { initialUrl: '/' })
    await waitFor(() => expect(server.reviews.size).toBe(1))
    expect(server.reviews.get(item.id)).toEqual({
      id: item.id,
      vehicle_id: 'vehicle-1',
      report_id: 'report-1',
      amendment_ids: ['amendment-1'],
      defects: [
        { id: 'd-1', revision: 3 },
        { id: 'd-2', revision: 5 },
        { id: 'd-3', revision: 1 },
        { id: 'd-4', revision: 7 },
      ],
      fleet_synced_at: syncedAt!.toISOString(),
      signer_id: dana,
      signed_at: expect.stringMatching(/Z$/),
      statement,
    })
    expect(server.inspections.size).toBe(0)
  })

  test('a trailer has its own review, and a post-trip has none', async () => {
    serve(vehicle(1, { last_report: lastReport(reviewDefect('d-1')) }), vehicle(3, { type_id: 'type-2', last_report: lastReport(reviewDefect('d-2')) }))
    await signIn()
    await choose()
    await press('Start Post-trip')
    await button('Rear, Not done')
    expect(await outbox()).toEqual([])
    await act(async () => testRouter.dismissAll())
    await choose()
    await press('Start Pre-trip')
    await press('Sign and start')
    await press('Add a trailer')
    await press(/^T-3, /)
    await press('Add to this walkaround')
    await press('Sign and add the trailer')
    await button('Remove T-3')
    await waitFor(() => expect([...server.reviews.values()].map(({ vehicle_id }) => vehicle_id)).toEqual(['vehicle-1', 'vehicle-3']))
  })

  test('a refused review says so in the list, and does not count as a signed inspection', async () => {
    server.routes['PUT /api/v1/report-reviews/{id}'] = () => refuse(403, 'forbidden')
    serve(vehicle(1, { last_report: lastReport(reviewDefect('d-1')) }))
    await signIn()
    await choose()
    await press('Start Pre-trip')
    await press('Sign and start')
    await button('Front, Not done')
    await settle()
    await screen.unmount()
    const database = await open()
    await database.db.runAsync('DELETE FROM inspections') // as if the driver had deleted it elsewhere
    await renderRouter('./src/app', { initialUrl: '/' })
    expect(await screen.findByText(text('walkaround.gone'))).toBeTruthy()
    await act(async () => testRouter.dismissAll())
    await press('Signed inspections')
    expect(await screen.findByText('T-1, review of the last report')).toBeTruthy()
    expect(screen.getByText(text('refused_review.forbidden'))).toBeTruthy()
  })

  describe('a defect that is still there', () => {
    const pending = [
      { ...defect('d-1'), component_id: 'lights', note: 'Left low beam is out' },
      { ...defect('d-2', 'minor'), component_id: null, zone_name: null, component_name: null, note: 'Rattles' },
      { ...defect('d-3'), component_id: null, zone_name: null, component_name: null, note: 'Smells of fuel' },
    ]
    const stillThere = 'Lights: Still there: Left low beam is out'

    async function openFront() {
      serve(vehicle(1, { vehicle_status: 'do_not_operate', pending_defects: pending }))
      await signIn()
      await choose()
      await press('I have read this')
      await press('Start Pre-trip')
      await press('Start the inspection')
      await press('Front, Not done')
      await press("Can't scan")
      await press('The tag is missing')
      await press('Continue without a photo')
      await screen.findByRole('radio', { name: 'Lights: OK' })
    }
    const lights = async () => {
      const database = await open()
      const [{ id }] = await loadWalkarounds(database, dana)
      const { inspections } = (await loadWalkaround(database, dana, id))!
      return { ...inspections[0].answers.get('lights')!, reports: inspections[0].vehicle.reports }
    }

    test('is offered at its component, and linked to it instead of reported again', async () => {
      await openFront()
      // Nothing is filled in.
      expect(screen.getByRole('radio', { name: 'Lights: Defect' })).toHaveProp('accessibilityState', { checked: false })
      expect(screen.getAllByRole('radio', { name: /Still there/ })).toHaveLength(1)
      await answer(stillThere)
      expect(await screen.findByLabelText('What is wrong with Lights?')).toHaveProp('value', 'Still there.')
      expect(screen.getByRole('radio', { name: 'Lights: Defect' })).toHaveProp('accessibilityState', { checked: true })
      expect(await lights()).toMatchObject({ result: 'defect', existingDefectId: 'd-1', note: 'Still there.', reports: [] })

      await answer('Glass: OK')
      await press('Back to the zones')
      await press('Cab, Not done')
      await answer('Papers: OK')
      await press('Back to the zones')
      await press('Review and sign')
      expect(await screen.findByText(`Safety-critical\nFront, Lights: Still there.\nReported before: Left low beam is out`)).toBeTruthy()
      await press('Sign and submit')
      await waitFor(() => expect(server.inspections.size).toBe(1))
      const [record] = server.inspections.values()
      expect(record.answers.find(({ component_id }) => component_id === 'lights')!.defect).toMatchObject({
        note: 'Still there.',
        existing_defect_id: 'd-1',
      })
    })

    test('can turn out to be another problem, which is a new report', async () => {
      await openFront()
      await answer(stillThere)
      await press('This is another problem with Lights')
      await waitFor(() => expect(screen.queryByRole('button', { name: 'This is another problem with Lights' })).toBeNull())
      expect(screen.getByLabelText('What is wrong with Lights?')).toHaveProp('value', '')
      await type('What is wrong with Lights?', 'Right one is out')
      await settle()
      expect((await lights()).reports).toHaveLength(1)
      // A note of the driver's own stays.
      await answer(stillThere)
      await button('This is another problem with Lights')
      expect(await lights()).toMatchObject({ existingDefectId: 'd-1', note: 'Right one is out', reports: [] })
    })

    test('may have no component, and then only fits an answer that is a defect', async () => {
      await openFront()
      expect(screen.queryByText(/Smells of fuel/)).toBeNull()
      await answer('Lights: Defect')
      // The server would not take a safety problem as the minor one.
      expect(await screen.findByRole('radio', { name: 'Lights: Still there: Smells of fuel' })).toBeTruthy()
      expect(screen.queryByText(/Rattles/)).toBeNull()
    })

    test('may be certified before the driver signs, and is then a new report', async () => {
      await openFront()
      await answer(stillThere)
      await button('This is another problem with Lights')
      server.routes['GET /api/v1/sync/reference'] = () => json(200, changes('2', { vehicles: [vehicle(1)] }))
      await settle()
      await screen.unmount()
      await renderRouter('./src/app', { initialUrl: '/' })
      expect(await screen.findByText(text('answer.not_open'))).toBeTruthy()
      expect(await screen.findByLabelText('What is wrong with Lights?')).toHaveProp('value', 'Still there.')
    })
  })
})

describe('on the phone', () => {
  const at = new Date('2026-12-28T10:42:00Z')
  const open = async (...vehicles: SyncReference['vehicles']) => {
    const database = await FleetDatabase.open(kilroyUrl)
    await database.apply([fleetWith(...vehicles)], at)
    return database
  }
  const review = async (database: FleetDatabase) => loadReview(database, (await database.vehicle('vehicle-1'))!)

  /** Signs a post-trip of T-1 with the given answer for its lights. */
  async function signPostTrip(database: FleetDatabase, change: AnswerChange): Promise<string> {
    const id = await startWalkaround(database, 'post_trip', { user: dana, vehicleId: 'vehicle-1' })
    const load = async () => (await loadWalkaround(database, dana, id))!
    const [inspection] = (await load()).inspections
    for (const zone of inspection.version.zones) {
      await saveFailedScan(database, inspection.id, zone.id, 'other')
      for (const component of zone.components) await saveAnswer(database, inspection, zone, component, component.id === 'lights' ? change : { result: 'ok' })
      if ('result' in change && zone.id === 'front') await saveAnswer(database, inspection, zone, zone.components[0], { note: 'Out' })
    }
    await signWalkaround(database, dana, id, statementFor(await load()))
    return inspection.id
  }

  test('a report that the server does not have yet is the last one, until the fleet data has it', async () => {
    const before = lastReport(reviewDefect('d-1'), reviewDefect('d-2', { status: 'open', certification: null }))
    const database = await open(vehicle(1, { last_report: before, pending_defects: [defect('d-2')] }))
    const id = await signPostTrip(database, { result: 'defect' })
    const known = await review(database)
    expect(known).toMatchObject({
      report: { id, type: 'post_trip', defects: [{ component_name: 'Lights', note: 'Out', revision: null, certification: null }] },
      others: [{ id: 'd-1', revision: 3 }],
    })

    // The review names the defect without a revision, because nobody has told the phone about it.
    const statement = text('last_report.statement', { unit: 'T-1' })
    await expect(startWalkaround(database, 'pre_trip', { user: dana, vehicleId: 'vehicle-1' })).rejects.toThrow('has to be reviewed')
    expect(await loadWalkarounds(database, dana)).toEqual([])
    await startWalkaround(database, 'pre_trip', { user: dana, vehicleId: 'vehicle-1', review: { seen: known, statement } })
    const [{ record }] = (await loadOutbox(database, dana)).filter(({ kind }) => kind === 'review')
    expect(record).toMatchObject({ report_id: id, defects: [{ id: known.report!.defects[0].id }, { id: 'd-1', revision: 3 }] })

    // A sync that began before the inspection was sent may not have it.
    const early = await database.sent()
    await database.db.runAsync('UPDATE submissions SET sent_at = ? WHERE id = ?', at.toISOString(), id)
    await database.apply([changes('2')], at, early)
    expect((await review(database)).report!.id).toBe(id)
    await database.apply([changes('3', { vehicles: [vehicle(1, { last_report: lastReport() })] })], at, await database.sent())
    expect((await review(database)).report!.id).toBe('report-1')
  })

  test('a report of a defect that is still there leads to the certification of that defect', async () => {
    const database = await open(vehicle(1, { last_report: null, pending_defects: [{ ...defect('d-1'), component_id: 'lights' }] }))
    await signPostTrip(database, { stillThere: 'd-1', note: 'Still there.' })
    expect((await review(database)).report!.defects).toMatchObject([{ id: 'd-1', note: 'Still there.', certification: null }])
    expect((await database.vehicle('vehicle-1'))!.reports).toEqual([])
    await database.apply([changes('2', { vehicles: [vehicle(1, { unreviewed_defects: [reviewDefect('d-1')] })] })], at)
    expect(await review(database)).toMatchObject({
      report: { defects: [{ id: 'd-1', revision: 3, certification: { kind: 'repaired' } }] },
      others: [],
    })
  })

  test('one that was certified in the meantime is a new defect of this phone', async () => {
    const database = await open(vehicle(1, { unreviewed_defects: [reviewDefect('d-1')] }))
    await signPostTrip(database, { stillThere: 'd-1', note: 'Still there.' })
    const { reports, vehicle_status } = (await database.vehicle('vehicle-1'))!
    expect([reports.length, vehicle_status]).toEqual([1, 'do_not_operate'])
    expect(await review(database)).toMatchObject({ report: { defects: [{ id: reports[0].id, revision: null }] }, others: [{ id: 'd-1' }] })
  })

  test('nothing is signed or started if the fleet data changed after the driver saw it', async () => {
    const database = await open(vehicle(1, { last_report: lastReport(reviewDefect('d-1', { status: 'open', certification: null })) }))
    const seen = await review(database)
    const statement = text('last_report.statement', { unit: 'T-1' })
    await database.apply([changes('2', { vehicles: [vehicle(1, { last_report: lastReport(reviewDefect('d-1')) })] })], at)
    const start = startWalkaround(database, 'pre_trip', { user: dana, vehicleId: 'vehicle-1', review: { seen, statement } })
    await expect(start).rejects.toThrow('has to be reviewed')
    expect(await loadOutbox(database, dana)).toEqual([])
    expect(await loadWalkarounds(database, dana)).toEqual([])
  })

  test('a last report that is not known until the next update stops nothing', async () => {
    const database = await open()
    await database.db.runAsync(`UPDATE vehicles SET record = json_remove(record, '$.last_report', '$.unreviewed_defects')`)
    expect(await review(database)).toEqual({ syncedAt: at.toISOString(), report: undefined, others: [] })
    await startWalkaround(database, 'pre_trip', { user: dana, vehicleId: 'vehicle-1' })
  })
})

test('no text of the app says that a vehicle is safe', () => {
  const texts = (node: object): string[] => Object.values(node).flatMap((one) => (typeof one === 'string' ? [one] : texts(one)))
  expect(texts(en).length).toBeGreaterThan(200)
  expect(texts(en).filter((one) => /\b(safe|safely|compliant|roadworthy|fit to drive|ready to drive)\b/i.test(one))).toEqual([])
})
