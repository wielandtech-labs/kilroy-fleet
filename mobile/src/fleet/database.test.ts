// SPDX-License-Identifier: Apache-2.0
import type { SyncReference } from '../../api/client.gen'
import { changes, defect, hold, kilroyUrl, tag, templateVersion, vehicle, wholeFleet } from '../test/server'
import { FleetDatabase } from './database'
import { migrations } from './schema'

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
  db.runAsync(`INSERT INTO inspections (id, user_id, vehicle_id, template_version_id) VALUES ('inspection-1', 'dana', 'vehicle-1', 'version-1')`)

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

describe('the status of a vehicle', () => {
  const report = (id: string, severity: 'safety' | 'minor' = 'safety') => ({
    id,
    vehicle_id: 'vehicle-1',
    component_id: 'component-1',
    zone_name: 'Front',
    component_name: 'Lights',
    severity,
    note: `Note of ${id}`,
  })
  const statusOf = async (fleet: FleetDatabase, id = 'vehicle-1') => {
    const one = await fleet.vehicle(id)
    // The list and the single vehicle always agree.
    expect((await fleet.vehicles()).find((vehicle) => vehicle.id === id)).toEqual(one)
    return one!.vehicle_status
  }

  test('is the one from the server, with its reasons', async () => {
    const fleet = await filled()
    expect(await statusOf(fleet)).toBe('ok')
    const held = vehicle(1, { vehicle_status: 'do_not_operate', hold, pending_defects: [defect('d-1')] })
    await fleet.apply([changes('2', { vehicles: [held] })], at)
    expect(await fleet.vehicle('vehicle-1')).toEqual({ ...held, reports: [], removed: false })
    await fleet.apply([changes('3', { vehicles: [vehicle(1)] })], at)
    expect(await statusOf(fleet)).toBe('ok')
  })

  test('counts what was reported on this phone, and never gets better by it', async () => {
    const fleet = await filled()
    await fleet.saveReport(report('d-1', 'minor'))
    expect(await statusOf(fleet)).toBe('open_defects')
    expect(await statusOf(fleet, 'vehicle-2')).toBe('ok')
    await fleet.saveReport(report('d-2'))
    expect(await statusOf(fleet)).toBe('do_not_operate')
    expect((await fleet.vehicle('vehicle-1'))!.reports).toEqual([report('d-1', 'minor'), report('d-2')])
    await fleet.saveReport(report('d-2', 'minor'))
    expect(await statusOf(fleet)).toBe('open_defects')
    await fleet.removeReport('d-1')
    await fleet.removeReport('d-2')
    expect(await statusOf(fleet)).toBe('ok')

    await fleet.apply([changes('2', { vehicles: [vehicle(1, { vehicle_status: 'do_not_operate', hold })] })], at)
    await fleet.saveReport(report('d-3', 'minor'))
    expect(await statusOf(fleet)).toBe('do_not_operate')
  })

  test('keeps an unsent report through a sync, a full download and leaving the server', async () => {
    const fleet = await filled()
    await fleet.saveReport(report('d-1'))
    await fleet.apply([changes('2')], at, await fleet.sent())
    await fleet.apply([wholeFleet], at, await fleet.sent())
    expect(await statusOf(fleet)).toBe('do_not_operate')
    await fleet.clear()
    await fleet.apply([wholeFleet], at)
    expect(await statusOf(fleet)).toBe('do_not_operate')
  })

  test('has no gap between sending a report and the next sync', async () => {
    const fleet = await filled()
    await fleet.saveReport(report('d-1'))
    const before = await fleet.sent() // of a sync that started before the report was sent
    await fleet.markSent(['d-1'])
    await fleet.removeReport('d-1') // too late: the server has it
    await fleet.apply([changes('2')], at, before)
    expect(await statusOf(fleet)).toBe('do_not_operate')

    // The server's copy replaces the phone's, and no defect is there twice.
    const known = vehicle(1, { vehicle_status: 'do_not_operate', pending_defects: [defect('d-1')] })
    await fleet.apply([changes('3', { vehicles: [known] })], at, before)
    expect((await fleet.vehicle('vehicle-1'))!.reports).toEqual([])
    await fleet.apply([changes('4')], at, await fleet.sent())
    await fleet.apply([changes('5', { vehicles: [vehicle(1)] })], at) // certified
    expect(await statusOf(fleet)).toBe('ok')
  })
})

test('a removed vehicle that an inspection still needs is marked, because its status is not updated', async () => {
  const fleet = await filled()
  await startInspection(fleet)
  await fleet.apply([changes('2', { removed_ids: ['vehicle-1'] })], at)
  expect((await fleet.vehicle('vehicle-1'))!.removed).toBe(true)
  expect((await fleet.vehicles()).map(({ id }) => id)).toEqual(['vehicle-2'])
})

test('vehicles are in the order of their numbers', async () => {
  const fleet = await filled()
  await fleet.apply([changes('2', { vehicles: [vehicle(10), vehicle(9)], removed_ids: ['vehicle-1'] })], at)
  expect((await fleet.vehicles()).map((one) => one.unit_number)).toEqual(['T-2', 'T-9', 'T-10'])
  expect(await fleet.vehicle('never-had')).toBeNull()
})

test('until the next sync, the name of a vehicle type still says whether it tows or is towed', async () => {
  const later = migrations.splice(5)
  const { db } = await FleetDatabase.open(kilroyUrl)
  migrations.push(...later)
  // TestTowingOfOlderTypes on the server has the same names.
  const names: [string, boolean, boolean][] = [
    ['Tractor', true, false],
    ['STRAIGHT TRUCK', true, false],
    ['Trailer', false, true],
    ['Truck trailer', false, true],
    ['Bus', false, false],
    ['Minibus', false, false],
    ['Bus (school)', false, false],
    ['Semi', true, true],
    ['Excavator', true, true],
    ['Business van', true, true],
    ['Bus_2', true, true],
    ['Busé', false, false],
  ]
  for (const [name] of names) {
    await db.runAsync('INSERT INTO vehicle_types (id, record) VALUES (?, ?)', name, JSON.stringify({ id: name, name }))
  }
  await db.runAsync('INSERT INTO sync_state VALUES (1, ?, ?)', '7', at.toISOString())
  const fleet = await FleetDatabase.open(kilroyUrl)
  const rows = await fleet.db.getAllAsync<{ record: string }>('SELECT record FROM vehicle_types ORDER BY rowid')
  expect(rows.map(({ record }) => JSON.parse(record))).toEqual(
    names.map(([name, can_tow, can_be_towed]) => ({ id: name, name, can_tow, can_be_towed })),
  )
  expect(await fleet.cursor()).toBeUndefined()
})

test('a phone with an earlier version of the database gets everything again', async () => {
  const later = migrations.splice(1)
  const { db } = await FleetDatabase.open(kilroyUrl)
  migrations.push(...later)
  const { last_report: _report, unreviewed_defects: _unreviewed, ...before } = vehicle(1)
  const { vehicle_status: _status, hold: _hold, pending_defects: _defects, ...old } = before
  await db.runAsync('INSERT INTO vehicles (id, unit_number, record) VALUES (?, ?, ?)', old.id, old.unit_number, JSON.stringify(old))
  await db.runAsync('INSERT INTO sync_state VALUES (1, ?, ?)', '7', at.toISOString())
  const fleet = await FleetDatabase.open(kilroyUrl)
  expect(await fleet.cursor()).toBeUndefined()
  expect((await fleet.summary()).syncedAt).toEqual(at)

  // Until then, its vehicles are there, but the phone does not claim to know their status.
  const known = { ...before, vehicle_status: null, reports: [], removed: false }
  expect(await fleet.vehicles()).toEqual([known])
  await fleet.apply([wholeFleet], at)
  expect((await fleet.vehicle('vehicle-1'))!.vehicle_status).toBe('ok')
})

test('a database from an earlier version of the app keeps its unsent work', async () => {
  const later = migrations.splice(4)
  const { db } = await FleetDatabase.open(kilroyUrl)
  migrations.push(...later)
  const record = '{"answers":[]}'
  await db.runAsync(
    `INSERT INTO submissions (id, user_id, walkaround_id, inspection_type, unit_number, signed_at, record)
    VALUES ('inspection-1', 'dana', 'walkaround-1', 'pre_trip', 'T-1', '2026-12-28T06:00:00Z', ?)`,
    record,
  )
  await db.runAsync(`INSERT INTO submission_photos (id, submission_id, sha256) VALUES ('photo-1', 'inspection-1', 'abc')`)
  const fleet = await FleetDatabase.open(kilroyUrl)
  expect(await fleet.db.getAllAsync('SELECT id, kind, record, sent_at FROM submissions')).toEqual([
    { id: 'inspection-1', kind: 'inspection', record, sent_at: null },
  ])
  expect(await fleet.db.getAllAsync('SELECT id FROM submission_photos')).toEqual([{ id: 'photo-1' }])
})
