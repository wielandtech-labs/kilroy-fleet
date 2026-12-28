// SPDX-License-Identifier: Apache-2.0
import type { SyncReference } from '../../api/client.gen'
import { changes, kilroyUrl, tag, templateVersion, vehicle, wholeFleet } from '../test/server'
import { FleetDatabase } from './database'

const at = new Date('2026-12-28T10:42:00Z')

async function filled() {
  const fleet = await FleetDatabase.open(kilroyUrl)
  await fleet.apply([wholeFleet], at)
  return fleet
}

async function ids({ db }: FleetDatabase, table: string, condition = 'true') {
  const rows = await db.getAllAsync<{ id: string }>(`SELECT id FROM ${table} WHERE ${condition} ORDER BY id`)
  return rows.map(({ id }) => id)
}

const startInspection = ({ db }: FleetDatabase) =>
  db.runAsync(`INSERT INTO inspections VALUES ('inspection-1', 'dana', 'vehicle-1', 'version-1')`)

/** Every row of every table, to see that nothing changed. */
async function everything({ db }: FleetDatabase) {
  const tables = ['sites', 'vehicle_types', 'vehicles', 'template_versions', 'tags', 'sync_state']
  return Promise.all(tables.map((table) => db.getAllAsync(`SELECT * FROM ${table} ORDER BY id`)))
}

test('keeps whole records, and still has them after a restart', async () => {
  await filled()
  const fleet = await FleetDatabase.open(kilroyUrl)
  expect(await fleet.summary()).toEqual({ vehicles: 2, syncedAt: at })
  expect(await fleet.cursor()).toBe('1')
  for (const [table, records] of [
    ['sites', wholeFleet.sites],
    ['vehicle_types', wholeFleet.vehicle_types],
    ['vehicles', wholeFleet.vehicles],
    ['template_versions', wholeFleet.template_versions],
  ] as const) {
    const rows = await fleet.db.getAllAsync<{ record: string }>(`SELECT record FROM ${table} ORDER BY id`)
    expect(rows.map(({ record }) => JSON.parse(record))).toEqual(records)
  }
  expect(await fleet.db.getAllAsync('SELECT * FROM tags')).toEqual([tag(1)])
})

test('applies changes, retirements and removals', async () => {
  const fleet = await filled()
  await fleet.apply(
    [
      changes('2', { vehicles: [vehicle(1, { unit_number: 'NEW' }), vehicle(3)], removed_ids: ['vehicle-2', 'never-had'] }),
      changes('3', { template_versions: [templateVersion(2)], removed_ids: ['version-1', 'tag-1'] }),
    ],
    at,
  )
  expect(await ids(fleet, 'vehicles')).toEqual(['vehicle-1', 'vehicle-3'])
  expect(await ids(fleet, 'vehicles', `unit_number = 'NEW' AND record->>'unit_number' = 'NEW'`)).toEqual(['vehicle-1'])
  expect(await ids(fleet, 'template_versions')).toEqual(['version-2'])
  expect(await ids(fleet, 'tags')).toEqual([])
  expect(await fleet.cursor()).toBe('3')
})

test('a page that starts over replaces everything before it', async () => {
  const fleet = await filled()
  await fleet.apply([changes('2', { vehicles: [vehicle(3)] }), changes('1', { reset: true, vehicles: [vehicle(4)] })], at)
  expect(await ids(fleet, 'vehicles')).toEqual(['vehicle-4'])
  for (const table of ['sites', 'vehicle_types', 'template_versions', 'tags']) expect(await ids(fleet, table)).toEqual([])
})

test('a sync that stops halfway changes nothing', async () => {
  const fleet = await filled()
  const before = await everything(fleet)
  const broken = changes('3', { tags: [{ ...tag(2), zone_id: null as unknown as string }] })
  await expect(
    fleet.apply([changes('2', { reset: true, vehicles: [vehicle(3)], removed_ids: ['vehicle-1'] }), broken], at),
  ).rejects.toThrow('NOT NULL')
  expect(await everything(fleet)).toEqual(before)
})

describe('with an unfinished inspection', () => {
  test.each<[string, SyncReference]>([
    ['removed', changes('2', { template_versions: [templateVersion(2)], removed_ids: ['version-1', 'vehicle-1', 'vehicle-2'] })],
    ['left out when the phone starts over', changes('2', { reset: true, template_versions: [templateVersion(2)] })],
  ])('its template version and vehicle stay when %s', async (_, page) => {
    const fleet = await filled()
    await startInspection(fleet)
    await fleet.apply([page], at)
    expect(await ids(fleet, 'template_versions')).toEqual(['version-1', 'version-2'])
    expect(await ids(fleet, 'vehicles')).toEqual(['vehicle-1'])
    // But no new inspection should use them.
    expect(await ids(fleet, 'template_versions', 'NOT removed')).toEqual(['version-2'])
    expect((await fleet.summary()).vehicles).toBe(0)

    await fleet.db.execAsync('DELETE FROM inspections')
    await fleet.apply([changes('3')], at)
    expect(await ids(fleet, 'template_versions')).toEqual(['version-2'])
    expect(await ids(fleet, 'vehicles')).toEqual([])
  })

  test('the database itself refuses to delete its template version', async () => {
    const fleet = await filled()
    await startInspection(fleet)
    await expect(fleet.db.execAsync('DELETE FROM template_versions')).rejects.toThrow('FOREIGN KEY')
  })

  test('leaving the server forgets the rest of the fleet', async () => {
    const fleet = await filled()
    await startInspection(fleet)
    await fleet.clear()
    expect(await ids(fleet, 'inspections')).toEqual(['inspection-1'])
    expect(await ids(fleet, 'template_versions')).toEqual(['version-1'])
    expect(await ids(fleet, 'vehicles')).toEqual(['vehicle-1'])
    expect(await ids(fleet, 'sites')).toEqual([])
    expect(await fleet.cursor()).toBeUndefined()
    expect(await fleet.summary()).toEqual({ vehicles: 0, syncedAt: null })
  })
})

test('a vehicle that comes back is offered again', async () => {
  const fleet = await filled()
  await startInspection(fleet)
  await fleet.apply([changes('2', { removed_ids: ['vehicle-1'] })], at)
  await fleet.apply([changes('3', { vehicles: [vehicle(1)] })], at)
  expect(await ids(fleet, 'vehicles', 'NOT removed')).toEqual(['vehicle-1', 'vehicle-2'])
})

test('servers do not share a database', async () => {
  await filled()
  for (const url of ['https://kilroy.example.org', `${kilroyUrl}:8443`]) {
    expect(await (await FleetDatabase.open(url)).summary()).toEqual({ vehicles: 0, syncedAt: null })
  }
})
