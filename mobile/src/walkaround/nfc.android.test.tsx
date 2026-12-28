// SPDX-License-Identifier: Apache-2.0
import '../test/android'
import { act, screen, waitFor } from '@testing-library/react-native'
import { NfcAdapter } from 'react-native-nfc-manager'
import { button, feelSignals, openFront, press, savedScans, wait } from '../test/app'
import { cameras, scanQr } from '../test/camera'
import { address, nfc } from '../test/nfc'
import { FakeServer, json, tagText, walkaroundFleet } from '../test/server'
import { text } from '../text'

jest.mock('expo-camera', () => jest.requireActual('../test/camera').mockCameraModule())

const code = '?u=04C767F2066180&n=000012&c=94EED9EE65337086'
const checklistIsOpen = () => screen.findByRole('radio', { name: 'Lights: OK' })

beforeEach(() => {
  const server = new FakeServer()
  server.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
  nfc.setting = 'on'
})

async function tap(...content: Parameters<typeof nfc.tap>) {
  await screen.findByText(text('nfc.where_android'))
  await act(async () => nfc.tap(...content))
}

test('one tap is one scan, even if the phone reads the tag several times', async () => {
  const felt = feelSignals()
  await openFront()
  await screen.findByText(text('nfc.where_android'))
  await act(async () => {
    for (const counter of ['12', '13', '14']) nfc.tap(address(tagText('b') + code.replace('12', counter)))
  })
  await checklistIsOpen()
  // The phone is still at the tag, and the app is already on the checklist.
  await act(async () => nfc.tap(address(tagText('b') + code)))
  await wait(2000)
  await act(async () => nfc.tap(address(tagText('b') + code)))
  expect(await savedScans()).toEqual([expect.objectContaining({ method: 'nfc_secure', raw: tagText('b') + code })])
  expect(felt).toEqual(['good'])
  // The phone's own sound would also praise a wrong tag.
  expect(nfc.readerMode & NfcAdapter.FLAG_READER_NO_PLATFORM_SOUNDS).not.toBe(0)
})

test.each([
  ['an empty tag', [], 'nfc.empty'],
  ['a tag that was removed too early', 'gone', 'nfc.lost'],
] as const)('%s offers the QR code after two tries, and can still be read', async (_, content, message) => {
  const failed = content === 'gone' ? content : []
  await openFront()
  await tap(failed)
  expect(await screen.findByText(text(message))).toBeTruthy()
  await tap(failed)
  expect(screen.queryByRole('button', { name: 'Scan the QR code instead' })).toBeNull()
  await wait(2000)
  await tap(failed)
  expect(await button('Scan the QR code instead')).toBeTruthy()
  expect(await savedScans()).toEqual([])
  await tap(address(tagText('b') + code))
  await checklistIsOpen()
  expect(await savedScans()).toHaveLength(1)
})

test("another company's tag records nothing", async () => {
  await openFront()
  await tap(address('https://example.com/menu'))
  expect(await screen.findByText(text('tag.not_a_tag'))).toBeTruthy()
  expect(await savedScans()).toEqual([])
})

describe('while NFC is off', () => {
  beforeEach(() => (nfc.setting = 'off'))

  test('the app leads to the switch, and scans once it is on', async () => {
    await openFront()
    expect(await screen.findByText(text('nfc.off'))).toBeTruthy()
    await press('Turn on NFC')
    expect(nfc.settingsOpened).toBe(1)
    await act(async () => nfc.switchTo('on'))
    await tap(address(tagText('b') + code))
    await checklistIsOpen()
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'nfc_secure' })])
  })

  test('the QR code works, and a tag that is read meanwhile does not count', async () => {
    await openFront()
    await press('Scan the QR code instead')
    await waitFor(() => expect(cameras).toHaveLength(1))
    await act(async () => nfc.tap(address(tagText('b') + code)))
    expect(await savedScans()).toEqual([])
    await scanQr(tagText('b'))
    await checklistIsOpen()
    expect(await savedScans()).toEqual([expect.objectContaining({ method: 'qr' })])
  })
})
