// SPDX-License-Identifier: Apache-2.0
import { act, screen, waitFor } from '@testing-library/react-native'
import { router } from 'expo-router'
import { renderRouter } from 'expo-router/testing-library'
import { button, feelSignals, openFront, press, savedScans, signIn, type, wait } from '../test/app'
import { cameras, scanQr } from '../test/camera'
import { address, canceled, nfc } from '../test/nfc'
import { FleetDatabase } from '../fleet/database'
import { FakeServer, json, kilroyUrl, tagText, walkaroundFleet } from '../test/server'
import { text } from '../text'
import { hasCode } from './tags'

jest.mock('expo-camera', () => jest.requireActual('../test/camera').mockCameraModule())

const code = '?u=04C767F2066180&n=000012&c=94EED9EE65337086'
const checklistIsOpen = () => screen.findByRole('radio', { name: 'Lights: OK' })

beforeEach(() => {
  const server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
  nfc.setting = 'on'
})

/** Holds a tag to the phone, once its sheet is open. */
async function tap(...content: Parameters<typeof nfc.tap>) {
  await waitFor(() => expect(nfc.isScanning).toBe(true))
  await act(async () => nfc.tap(...content))
}

describe('a tap', () => {
  test('on a secure tag saves its whole text, opens the checklist and says so', async () => {
    const felt = feelSignals()
    await openFront()
    await tap(address(tagText('b') + code))
    expect(await checklistIsOpen()).toBeTruthy()
    expect(screen.getByText('✓ Tag read: Front')).toBeTruthy()
    expect(await savedScans()).toEqual([
      expect.objectContaining({ zoneId: 'front', method: 'nfc_secure', raw: tagText('b') + code, tagKnown: true }),
    ])
    expect(felt).toEqual(['good'])
    expect(nfc.sheet).toEqual([text('nfc.prompt'), text('nfc.read')])
    expect(nfc.isScanning).toBe(false)
  })

  test('on a tag without a code counts as plain', async () => {
    await openFront()
    await tap(address(tagText('b')))
    await checklistIsOpen()
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'nfc_plain', raw: tagText('b') })])
  })

  test('finds the vehicle to inspect', async () => {
    await signIn()
    await press('Start an inspection')
    await press('Scan a tag on the vehicle')
    await tap(address(tagText('b') + code))
    expect(await screen.findByText('✓ Tag read: T-1')).toBeTruthy()
    await press('Start Pre-trip')
    await press('Start the inspection')
    await press('Front, Not done')
    await checklistIsOpen()
    expect(await savedScans()).toEqual([expect.objectContaining({ zoneId: 'front', method: 'nfc_secure' })])
  })

  test('on the tag of another zone says so, and records nothing', async () => {
    const felt = feelSignals()
    await openFront()
    await tap(address(tagText('c') + code))
    expect(await screen.findByText('That tag belongs to T-1, Rear. Nothing was recorded for Front.')).toBeTruthy()
    expect(felt).toEqual(['bad'])
    expect(await savedScans()).toEqual([])
    await press('Scan again')
    await tap(address(tagText('b') + code))
    await checklistIsOpen()
    expect(await savedScans()).toHaveLength(1)
  })
})

test('a code needs all three values', () => {
  expect(hasCode(tagText('b') + code)).toBe(true)
  for (const query of ['', '?', '?u=1&n=2', '?n=2&c=3', '?un=1&c=2', '#?u=1&n=2&c=3']) expect([query, hasCode(tagText('b') + query)]).toEqual([query, false])
})

describe("another company's tag", () => {
  test.each([
    ['with a web address', address('https://example.com/menu')],
    ['with something else than an address', [{ tnf: 1, type: [0x54], payload: [2, 0x65, 0x6e, 0x48, 0x69] }]],
  ])('%s records nothing', async (_, content) => {
    const felt = feelSignals()
    await openFront()
    await tap(content)
    expect(await screen.findByText(text('tag.not_a_tag'))).toBeTruthy()
    expect(felt).toEqual(['bad'])
    expect(await savedScans()).toEqual([])
  })

  test('that is a Kilroy tag of another fleet is left to the server', async () => {
    await openFront()
    await tap(address(tagText('z') + code))
    expect(await screen.findByText(text('zone.unknown_tag'))).toBeTruthy()
    expect(screen.queryByText('✓ Tag read: Front')).toBeNull()
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'nfc_secure', tagKnown: false })])
  })
})

describe('a tag that cannot be read', () => {
  test.each([
    ['is empty', [], 'nfc.empty'],
    ['holds an empty record', [{ tnf: 0, type: [], payload: [] }], 'nfc.empty'],
    ['was removed too early', 'gone', 'nfc.lost'],
  ] as const)('because it %s offers the QR code after the second try', async (_, content, message) => {
    const felt = feelSignals()
    const failed = content === 'gone' ? content : [...content].map((record) => ({ ...record, type: [], payload: [] }))
    await openFront()
    await tap(failed)
    expect(await screen.findByText(text(message))).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Scan the QR code instead' })).toBeNull()
    // The phone reads it again at once, in the same tap.
    await tap(failed)
    expect(screen.queryByRole('button', { name: 'Scan the QR code instead' })).toBeNull()
    expect(felt).toEqual(['bad'])

    await wait(2000)
    await tap(failed)
    expect(felt).toEqual(['bad', 'bad'])
    expect(nfc.sheet.at(-1)).toBe(`Failed: ${text(message)}`)
    expect(await savedScans()).toEqual([])
    await press('Scan the QR code instead')
    await scanQr(tagText('b'))
    await checklistIsOpen()
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'qr' })])
  })

  test('at first is read on the next try, without opening the sheet again', async () => {
    await openFront()
    await tap('gone')
    await screen.findByText(text('nfc.lost'))
    await tap(address(tagText('b') + code))
    await checklistIsOpen()
    expect(await savedScans()).toHaveLength(1)
    expect(nfc.sheet).toEqual([text('nfc.prompt'), text('nfc.read')])
  })
})

test('a canceled read records nothing, is no failure, and can start again', async () => {
  const felt = feelSignals()
  await openFront()
  for (let times = 0; times < 3; times++) {
    await waitFor(() => expect(nfc.isScanning).toBe(true))
    await act(async () => nfc.close(canceled))
    expect(await button('Scan the tag')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Scan the QR code instead' })).toBeNull()
    await press('Scan the tag')
  }
  expect(felt).toEqual([])
  expect(await savedScans()).toEqual([])
  await tap(address(tagText('b') + code))
  await checklistIsOpen()
  expect(await savedScans()).toHaveLength(1)
})

test('a phone that refuses to scan offers the QR code', async () => {
  nfc.refusal = 'NFCError:2'
  await openFront()
  expect(await screen.findByText(text('nfc.broken'))).toBeTruthy()
  await press('Scan the QR code instead')
  await scanQr(tagText('b'))
  await checklistIsOpen()
  nfc.refusal = null
})

test('leaving the scan closes the sheet', async () => {
  await openFront()
  await waitFor(() => expect(nfc.isScanning).toBe(true))
  await press("Can't scan")
  await button('The tag is missing')
  await waitFor(() => expect(nfc.isScanning).toBe(false))
})

describe('a phone without NFC', () => {
  beforeEach(() => (nfc.setting = 'none'))

  test('shows the camera at once, and can be given as a reason', async () => {
    await openFront()
    await waitFor(() => expect(cameras).toHaveLength(1))
    expect(nfc.sheet).toEqual([])
    await press("Can't scan")
    await press('This phone cannot read NFC tags')
    await press('Continue without a photo')
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'none', reason: 'phone_no_nfc' })])
  })

  test('is no reason on a phone that has it', async () => {
    nfc.setting = 'on'
    await openFront()
    await press("Can't scan")
    await button('The tag is missing')
    await wait()
    expect(screen.queryByRole('button', { name: 'This phone cannot read NFC tags' })).toBeNull()
  })
})

describe("a tag's web address never creates a scan", () => {
  const { pathname } = new URL(tagText('b'))
  const links = [
    pathname + code,
    tagText('b') + code,
    `kilroy-fleet://${pathname}${code}`,
    `/scan-tag?raw=${encodeURIComponent(tagText('b') + code)}`,
    `/begin?vehicle=vehicle-1&scan=${encodeURIComponent(tagText('b') + code)}`,
  ]

  test.each(links)('when the app opens %s', async (link) => {
    await openFront()
    await wait()
    const database = await FleetDatabase.open(kilroyUrl)
    const { id } = (await database.db.getFirstAsync<{ id: string }>('SELECT id FROM inspections'))!
    const toZone = `/zone?inspection=${id}&zone=front&step=scan&raw=${encodeURIComponent(tagText('b') + code)}`
    for (const target of [link, toZone]) {
      // The app is closed, and the link starts it. Then it is open.
      await screen.unmount()
      await renderRouter('./src/app', { initialUrl: target })
      await wait(100)
      await act(async () => router.push(target as '/'))
      await wait(100)
      expect(await savedScans()).toEqual([])
      expect(screen.queryByRole('radio', { name: 'Lights: OK' })).toBeNull()
      expect(screen.queryByText(/Tag read/)).toBeNull()
    }
  })

  test('when it starts an inspection from a link', async () => {
    await signIn()
    await act(async () => router.push(links[4] as '/'))
    await press('Start Pre-trip')
    await press('Start the inspection')
    await press('Front, Not done')
    expect(await button("Can't scan")).toBeTruthy()
    expect(await savedScans()).toEqual([])
  })

  test('when a driver pastes it', async () => {
    await signIn()
    await press('Start an inspection')
    await type('Search by unit number', tagText('b') + code)
    await waitFor(() => expect(screen.queryByRole('button', { name: /^T-1/ })).toBeNull())
    expect(await savedScans()).toEqual([])
  })
})
