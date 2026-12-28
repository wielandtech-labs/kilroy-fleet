// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen, waitFor } from '@testing-library/react-native'
import { router } from 'expo-router'
import { renderRouter } from 'expo-router/testing-library'
import { AppState } from 'react-native'
import type { Tag, TagPlace, TagReplacement, VehicleZone } from '../../api/client.gen'
import { address, nfc } from '../test/nfc'
import { FakeServer, json, refuse, tagText, walkaroundFleet } from '../test/server'
import { text } from '../text'

const mockCameras: { onBarcodeScanned: (event: { data: string }) => void }[] = []
jest.mock('expo-camera', () => {
  const { useEffect } = jest.requireActual<typeof import('react')>('react')
  return {
    CameraView: ({ onBarcodeScanned }: (typeof mockCameras)[0]) => {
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

/** Names the tag with the text `tagText(letter)`. */
const publicId = (letter: string) => `${letter.repeat(25)}a`
const code = (letter: string) => `${letter.repeat(4)} ${letter.repeat(4)}`

interface Zone extends Omit<VehicleZone, 'tag'> {
  vehicle: string
  tag?: string
}

/** Keeps tags in zones, with the rules of the real server. */
class TagServer extends FakeServer {
  tags = new Map<string, Pick<Tag, 'status' | 'retired_reason'>>()
  zones: Zone[] = []
  changes = 0

  constructor() {
    super()
    this.roles = ['admin']
    this.routes['GET /api/v1/sync/reference'] = () => json(200, walkaroundFleet)
    this.routes['POST /api/v1/tags/lookup'] = ({ address }) => {
      const letter = address.split('/t/')[1][0]
      return this.tags.has(letter) ? json(200, this.tag(letter)) : refuse(404, 'not_found')
    }
    this.routes['GET /api/v1/vehicle-zones'] = (_body, _token, query) => {
      const vehicle = query.get('vehicle_id')!
      const zones = this.zones.filter((zone) => zone.vehicle === vehicle)
      return json(200, {
        items: [{ vehicle_id: vehicle, zones: zones.map(({ tag, ...zone }) => ({ ...zone, tag: tag && this.tag(tag) })) }],
        next_cursor: null,
      })
    }
    for (const number of [1, 2]) {
      this.routes[`GET /api/v1/vehicles/vehicle-${number}`] = () => json(200, { id: `vehicle-${number}`, unit_number: `T-${number}` })
    }
    for (const letter of 'abcdefg') {
      this.tags.set(letter, { status: 'unassigned', retired_reason: null })
      this.routes[`POST /api/v1/tags/tag-${letter}/assign`] = (body) => this.assign(letter, body as unknown as TagPlace)
      this.routes[`POST /api/v1/tags/tag-${letter}/replace`] = (body) => this.replace(letter, body as unknown as TagReplacement)
    }
  }

  addZones(vehicle: string, ...names: string[]) {
    this.zones.push(...names.map((name) => ({ vehicle, zone_id: name.toLowerCase(), name, in_use: true, requires_scan: true })))
  }

  zone(vehicle: string, id: string) {
    return this.zones.find((zone) => zone.vehicle === vehicle && zone.zone_id === id)!
  }

  put(letter: string, vehicle: string, id: string) {
    this.changes++
    const from = this.zones.find((zone) => zone.tag === letter)
    if (from) from.tag = undefined
    this.zone(vehicle, id).tag = letter
    this.tags.get(letter)!.status = 'active'
  }

  private assign(letter: string, { vehicle_id, zone_id, move }: TagPlace) {
    if (!this.roles.includes('admin')) return refuse(403, 'forbidden')
    const target = this.zone(vehicle_id, zone_id)
    if (target.tag !== undefined) return refuse(409, 'zone_has_tag')
    if (this.zones.some((zone) => zone.tag === letter) && !move) return refuse(409, 'tag_in_use')
    this.put(letter, vehicle_id, zone_id)
    return json(200, this.tag(letter))
  }

  private replace(letter: string, { new_tag_id, reason, move }: TagReplacement) {
    const target = this.zones.find((zone) => zone.tag === letter)
    if (target === undefined) return refuse(409, 'tag_unassigned')
    const next = new_tag_id.replace('tag-', '')
    if (this.zones.some((zone) => zone.tag === next) && !move) return refuse(409, 'tag_in_use')
    this.tags.set(letter, { status: 'retired', retired_reason: reason })
    this.put(next, target.vehicle, target.zone_id)
    return json(200, this.tag(next))
  }

  private tag(letter: string): Tag {
    const at = this.zones.find((zone) => zone.tag === letter)
    const id = `tag-${letter}`
    const time = '2026-12-28T06:00:00Z'
    return {
      id,
      public_id: publicId(letter),
      created_at: time,
      retired_at: null,
      ...this.tags.get(letter)!,
      assignment: at && {
        id: `assignment-${letter}-${at.vehicle}-${at.zone_id}`,
        tag_id: id,
        vehicle_id: at.vehicle,
        zone_id: at.zone_id,
        started_at: time,
        ended_at: null,
      },
    }
  }
}

let server: TagServer
beforeEach(() => {
  mockCameras.length = 0
  server = new TagServer()
  server.addZones('vehicle-1', 'Front', 'Rear')
  server.addZones('vehicle-2', 'Front')
})

const button = (name: string | RegExp) => screen.findByRole('button', { name })
const press = async (name: string | RegExp) => fireEvent.press(await button(name))
const type = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)
const settle = () => act(async () => void (await jest.advanceTimersByTimeAsync(20))) // the router's tests stop the clock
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

async function openVehicle() {
  await signIn()
  await press('Assign tags')
  await press('T-1, No open defects')
}

async function openZone(name: RegExp) {
  await openVehicle()
  await press(name)
}

async function scan(letter: string) {
  await waitFor(() => expect(mockCameras).toHaveLength(1))
  await act(async () => mockCameras[0].onBarcodeScanned({ data: tagText(letter) }))
}

test('tags a vehicle with five zones without leaving the flow', async () => {
  server.zones = []
  const names = ['Cab', 'Front', 'Driver side', 'Rear', 'Passenger side']
  server.addZones('vehicle-1', ...names)
  await openVehicle()
  expect(await screen.findByText('0 of 5 zones have a tag.')).toBeTruthy()
  await press('Cab: no tag')
  for (const [at, letter] of [...'abcde'].entries()) {
    await scan(letter)
    expect(await screen.findByText(`✓ You scanned tag ${code(letter)}.`)).toBeTruthy()
    expect(server.changes).toBe(at)
    await press(`Assign to T-1, ${names[at]}`)
    expect(await screen.findByText(`${at + 1} of 5 zones have a tag.`)).toBeTruthy()
    if (at < 4) await press(`Next zone: ${names[at + 1]}`)
  }
  expect(server.zones.map(({ tag }) => tag)).toEqual([...'abcde'])
  expect(screen.queryByRole('button', { name: /^Next zone/ })).toBeNull()
  await press('Show all zones of T-1')
  expect(await button(`Rear: tag ${code('d')}`)).toBeTruthy()
}, 20_000) // five times as many steps as the others

test('takes a tag by NFC, with its whole text', async () => {
  nfc.setting = 'on'
  const raw = `${tagText('a')}?u=04C767F2066180&n=000012&c=94EED9EE65337086`
  const looked: string[] = []
  const lookUp = server.routes['POST /api/v1/tags/lookup']
  server.routes['POST /api/v1/tags/lookup'] = (body, ...rest) => {
    looked.push(body.address)
    return lookUp(body, ...rest)
  }
  await openZone(/^Front/)
  expect(await screen.findByText(text('tagging.hold', { unit: 'T-1', zone: 'Front' }))).toBeTruthy()
  await waitFor(() => expect(nfc.isScanning).toBe(true))
  await act(async () => nfc.tap(address(raw)))
  await press('Assign to T-1, Front')
  expect(await screen.findByText(text('tagging.saved', { code: code('a'), unit: 'T-1', zone: 'Front' }))).toBeTruthy()
  expect(server.zone('vehicle-1', 'front').tag).toBe('a')
  expect(new Set(looked)).toEqual(new Set([raw]))
})

test('after a zone comes the next one without a tag, also from the start', async () => {
  server.addZones('vehicle-1', 'Roof', 'Side')
  server.put('a', 'vehicle-1', 'roof')
  server.zone('vehicle-1', 'side').requires_scan = false
  await openZone(/^Rear/)
  await scan('b')
  await press('Assign to T-1, Rear')
  await press('Next zone: Front')
  expect(await screen.findByText(text('tagging.scan', { unit: 'T-1', zone: 'Front' }))).toBeTruthy()
})

describe('a tag that is in use elsewhere', () => {
  test('shows where, and moves only after a yes', async () => {
    server.put('a', 'vehicle-2', 'front')
    await openZone(/^Rear/)
    await scan('a')
    expect(await screen.findByText(text('tagging.in_use', { unit: 'T-2', zone: 'Front' }))).toBeTruthy()
    await settle()
    expect(server.changes).toBe(1)
    await press('Scan again')
    await scan('a')
    await press('Move to T-1, Rear')
    expect(await screen.findByText(text('tagging.saved', { code: code('a'), unit: 'T-1', zone: 'Rear' }))).toBeTruthy()
    expect(server.zone('vehicle-2', 'front').tag).toBeUndefined()
    expect(server.zone('vehicle-1', 'rear').tag).toBe('a')
  })

  test('leaves its zone on the same vehicle without a tag', async () => {
    server.put('a', 'vehicle-1', 'front')
    await openZone(/^Rear/)
    await scan('a')
    await press('Move to T-1, Rear')
    expect(await screen.findByText('1 of 2 zones have a tag.')).toBeTruthy()
    expect(await button('Next zone: Front')).toBeTruthy()
  })

  test('is not moved if it went somewhere else since it was shown', async () => {
    server.put('a', 'vehicle-2', 'front')
    await openZone(/^Rear/)
    await scan('a')
    await button('Move to T-1, Rear')
    server.put('a', 'vehicle-1', 'front')
    await press('Move to T-1, Rear')
    expect(await screen.findByText(text('tagging.changed'))).toBeTruthy()
    expect(server.zone('vehicle-1', 'front').tag).toBe('a')
    await press('Scan again')
    await scan('a')
    expect(await screen.findByText(text('tagging.in_use', { unit: 'T-1', zone: 'Front' }))).toBeTruthy()
  })
})

describe('replacing a tag', () => {
  beforeEach(() => server.put('a', 'vehicle-1', 'front'))

  test('needs a reason, and retires the old one', async () => {
    await openZone(/^Front/)
    expect(await screen.findByText(text('tagging.replaces', { code: code('a') }))).toBeTruthy()
    await scan('b')
    await press('Replace the tag of T-1, Front')
    expect(await screen.findByText(text('tagging.reason_needed'))).toBeTruthy()
    expect(server.changes).toBe(1)
    await type(text('tagging.reason'), ' Fell off ')
    await press('Replace the tag of T-1, Front')
    expect(await screen.findByText(text('tagging.saved', { code: code('b'), unit: 'T-1', zone: 'Front' }))).toBeTruthy()
    expect(server.tags.get('a')).toEqual({ status: 'retired', retired_reason: 'Fell off' })
  })

  test('with one from another zone shows where that is', async () => {
    server.put('b', 'vehicle-2', 'front')
    await openZone(/^Front/)
    await scan('b')
    expect(await screen.findByText(text('tagging.in_use', { unit: 'T-2', zone: 'Front' }))).toBeTruthy()
    await type(text('tagging.reason'), 'Torn')
    await press('Replace the tag of T-1, Front')
    await screen.findByText(text('tagging.saved', { code: code('b'), unit: 'T-1', zone: 'Front' }))
    expect(server.zone('vehicle-2', 'front').tag).toBeUndefined()
  })

  test('is not done if someone else replaced it since', async () => {
    await openZone(/^Front/)
    await scan('b')
    await type(text('tagging.reason'), 'Torn')
    server.put('c', 'vehicle-1', 'front')
    await press('Replace the tag of T-1, Front')
    expect(await screen.findByText(text('tagging.changed'))).toBeTruthy()
    expect(server.tags.get('c')!.status).toBe('active')
    await press('Scan again')
    expect(await screen.findByText(text('tagging.replaces', { code: code('c') }))).toBeTruthy()
  })

  test('counts a damaged tag as missing', async () => {
    server.tags.get('a')!.status = 'damaged'
    await openVehicle()
    expect(await screen.findByText('0 of 2 zones have a tag.')).toBeTruthy()
    expect(await button(`Front: tag ${code('a')} is damaged`)).toBeTruthy()
  })
})

test('says why a scanned code cannot be used', async () => {
  server.put('a', 'vehicle-1', 'front')
  server.tags.get('b')!.status = 'retired'
  server.tags.get('c')!.status = 'damaged'
  await openZone(/^Front/)
  for (const [letter, message] of [
    ['a', text('tagging.already_here', { code: code('a') })],
    ['b', text('tagging.retired', { code: code('b') })],
    ['c', text('tagging.damaged', { code: code('c') })],
    ['z', text('tagging.unknown')],
    ['1', text('tag.not_a_tag')],
  ]) {
    await scan(letter)
    expect(await screen.findByText(message)).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Replace/ })).toBeNull()
    await press('Scan again')
  }
  expect(server.changes).toBe(1)
})

describe('without a connection', () => {
  test('nothing can be assigned, and the vehicle opens once there is one', async () => {
    await signIn()
    server.online = false
    await press('Assign tags')
    await press('T-1, No open defects')
    expect(await screen.findByText(text('tagging.no_connection'))).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Front/ })).toBeNull()
    server.online = true
    await press('Try again')
    expect(await button('Front: no tag')).toBeTruthy()
  })

  test('a lost answer is no reason to assign or replace twice', async () => {
    server.put('a', 'vehicle-1', 'front')
    const route = 'POST /api/v1/tags/tag-a/replace'
    const replace = server.routes[route]
    server.routes[route] = (...request) => {
      void replace(...request)
      throw new TypeError('fetch failed')
    }
    await openZone(/^Front/)
    await scan('b')
    await type(text('tagging.reason'), 'Torn')
    await press('Replace the tag of T-1, Front')
    expect(await screen.findByText(text('tagging.no_connection'))).toBeTruthy()
    await press('Replace the tag of T-1, Front')
    expect(await screen.findByText(text('tagging.saved', { code: code('b'), unit: 'T-1', zone: 'Front' }))).toBeTruthy()
    expect(server.count(route)).toBe(1)
  })
})

describe('someone without the admin role', () => {
  test.each([['driver'], ['mechanic'], ['manager']])('as a %s, does not see the mode and cannot open it', async (role) => {
    server.roles = [role]
    await signIn()
    expect(screen.queryByRole('button', { name: 'Assign tags' })).toBeNull()
    for (const path of ['/tag-pick', '/tag-vehicle?vehicle=vehicle-1', '/tag-zone?vehicle=vehicle-1&zone=front'] as const) {
      await act(async () => router.push(path))
      expect(await button('Start an inspection')).toBeTruthy()
    }
    expect(server.count('GET /api/v1/vehicle-zones')).toBe(0)
  })

  test('is refused by the server if the role went away since', async () => {
    await openZone(/^Front/)
    await scan('a')
    server.roles = ['driver']
    await press('Assign to T-1, Front')
    expect(await screen.findByText(text('tagging.not_admin'))).toBeTruthy()
    expect(server.changes).toBe(0)
  })

  test('loses the mode when the app opens again, also where it was open', async () => {
    await openZone(/^Front/)
    await settle()
    server.roles = ['driver']
    await screen.unmount()
    await openApp()
    expect(await button('Start an inspection')).toBeTruthy()
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Assign tags' })).toBeNull())
    await press('Start an inspection')
    expect(await button('T-1, No open defects')).toBeTruthy()
  })
})

test('the mode closes when the role is gone while it is open', async () => {
  const listen = jest.spyOn(AppState, 'addEventListener')
  await openZone(/^Front/)
  await settle()
  server.roles = ['driver']
  await act(async () => listen.mock.calls.forEach(([, listener]) => listener('active')))
  expect(await button('Start an inspection')).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Assign tags' })).toBeNull()
  await press('Start an inspection')
  expect(await button('T-1, No open defects')).toBeTruthy()
})

test('shows zones that no template has any more, and those that need no scan', async () => {
  server.zone('vehicle-1', 'front').requires_scan = false
  server.zone('vehicle-1', 'rear').in_use = false
  await openVehicle()
  expect(await button('Front: no tag. Templates do not ask for a scan here')).toBeTruthy()
  expect(screen.getByText(text('tagging.none_needed'))).toBeTruthy()
  expect(screen.getByText(text('tagging.not_in_use', { zone: 'Rear' }))).toBeTruthy()
})
