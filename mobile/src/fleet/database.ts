// SPDX-License-Identifier: Apache-2.0
import { defaultDatabaseDirectory, openDatabaseAsync, type SQLiteDatabase } from 'expo-sqlite'
import { Platform } from 'react-native'
import type { SyncReference } from '../../api/client.gen'
import { excludeFolder } from '../../modules/backup-exclusion'
import { migrations } from './schema'
import { withReports, type KnownVehicle, type ReportedDefect, type SavedVehicle } from './status'

export interface FleetSummary {
  vehicles: number
  /** Null until a sync has finished. */
  syncedAt: Date | null
}

/**
 * Keeps the databases of all servers, and the files that SQLite puts beside them, out of iPhone backups.
 * Runs at every start, because earlier versions of the app did not do this.
 */
export function keepOutOfBackups(): void {
  if (Platform.OS !== 'ios') return
  try {
    excludeFolder(defaultDatabaseDirectory)
  } catch {
    // Drivers can still work, and the next start tries again.
  }
}

async function connect(name: string, options?: { useNewConnection: boolean }): Promise<SQLiteDatabase> {
  const db = await openDatabaseAsync(name, options)
  // Writing waits for another connection that is writing. The last two hold for one connection.
  await db.execAsync('PRAGMA journal_mode = WAL; PRAGMA busy_timeout = 10000; PRAGMA foreign_keys = ON')
  return db
}

const selectReports = 'SELECT id, vehicle_id, component_id, zone_name, component_name, severity, note FROM reported_defects'

/** What the server has and the fleet data may not show yet. */
export interface Sent {
  defects: string[]
  submissions: string[]
}

/**
 * What the phone knows about one fleet. Each server has its own file, so that work for one
 * server can wait there while the phone is connected to another.
 */
export class FleetDatabase {
  private constructor(
    private readonly name: string,
    readonly db: SQLiteDatabase,
  ) {}

  static async open(serverUrl: string): Promise<FleetDatabase> {
    const name = `fleet-${serverUrl.toLowerCase().replace(/[^a-z0-9.-]/g, '_')}.db`
    const db = await connect(name)
    const { user_version: version } = (await db.getFirstAsync<{ user_version: number }>('PRAGMA user_version'))!
    for (let next = version; next < migrations.length; next++) {
      await db.withTransactionAsync(() => db.execAsync(`${migrations[next]}; PRAGMA user_version = ${next + 1}`))
    }
    return new FleetDatabase(name, db)
  }

  /**
   * Runs a task in one transaction, on a connection of its own. On the shared connection, what
   * other code writes in the meantime would become part of the transaction.
   */
  private async transaction(task: (db: SQLiteDatabase) => Promise<void>): Promise<void> {
    const t0 = Date.now()
    const db = await connect(this.name, { useNewConnection: true })
    const t1 = Date.now()
    try {
      await db.withTransactionAsync(() => task(db))
    } finally {
      const t2 = Date.now()
      await db.closeAsync()
      console.log(`KN parts ${t1 - t0} ${t2 - t1} ${Date.now() - t2}`)
    }
  }

  /** Runs a task that makes several changes. They are all saved, or none if it fails. */
  async change(task: (database: FleetDatabase) => Promise<void>): Promise<void> {
    await this.transaction((db) => task(new FleetDatabase(this.name, db)))
  }

  async summary(): Promise<FleetSummary> {
    const row = await this.db.getFirstAsync<{ vehicles: number; synced_at: string | null }>(
      `SELECT (SELECT count(*) FROM vehicles WHERE NOT removed) AS vehicles,
        (SELECT synced_at FROM sync_state) AS synced_at`,
    )
    return { vehicles: row!.vehicles, syncedAt: row!.synced_at === null ? null : new Date(row!.synced_at) }
  }

  /** Where the next sync goes on, or undefined to get everything. */
  async cursor(): Promise<string | undefined> {
    const row = await this.db.getFirstAsync<{ cursor: string | null }>('SELECT cursor FROM sync_state')
    return row?.cursor ?? undefined
  }

  /** The vehicles that can be inspected, by unit number: T-9 comes before T-10. */
  async vehicles(): Promise<KnownVehicle[]> {
    const rows = await this.db.getAllAsync<{ record: string }>('SELECT record FROM vehicles WHERE NOT removed')
    const reports = new Map<string, ReportedDefect[]>()
    for (const report of await this.db.getAllAsync<ReportedDefect>(selectReports)) {
      reports.set(report.vehicle_id, [...(reports.get(report.vehicle_id) ?? []), report])
    }
    return rows
      .map(({ record }) => JSON.parse(record) as SavedVehicle)
      .map((vehicle) => withReports(vehicle, reports.get(vehicle.id) ?? []))
      .sort((a, b) => a.unit_number.localeCompare(b.unit_number, undefined, { numeric: true }))
  }

  /** One vehicle, or null if it is not on the phone. */
  async vehicle(id: string): Promise<KnownVehicle | null> {
    const row = await this.db.getFirstAsync<{ record: string; removed: number }>('SELECT record, removed FROM vehicles WHERE id = ?', id)
    if (row === null) return null
    const reports = await this.db.getAllAsync<ReportedDefect>(`${selectReports} WHERE vehicle_id = ?`, id)
    return withReports(JSON.parse(row.record) as SavedVehicle, reports, row.removed === 1)
  }

  /** Adds a defect that the driver just reported, or changes one that is not sent yet. */
  async saveReport({ id, vehicle_id, component_id, zone_name, component_name, severity, note }: ReportedDefect): Promise<void> {
    await this.db.runAsync(
      `INSERT INTO reported_defects (id, vehicle_id, component_id, zone_name, component_name, severity, note) VALUES (?, ?, ?, ?, ?, ?, ?)
      ON CONFLICT (id) DO UPDATE SET severity = excluded.severity, note = excluded.note`,
      id,
      vehicle_id,
      component_id,
      zone_name,
      component_name,
      severity,
      note,
    )
  }

  /** Takes back a defect that is not sent, such as when the driver changes the answer. */
  async removeReport(id: string): Promise<void> {
    await this.db.runAsync('DELETE FROM reported_defects WHERE id = ? AND NOT sent', id)
  }

  /** Notes that the server has these defects. They stay until a sync that starts later is saved. */
  async markSent(ids: string[]): Promise<void> {
    await this.db.runAsync('UPDATE reported_defects SET sent = 1 WHERE id IN (SELECT value FROM json_each(?))', JSON.stringify(ids))
  }

  /** What the server has. Read it before a sync, and give it to `apply`. */
  async sent(): Promise<Sent> {
    const ids = async (query: string) => (await this.db.getAllAsync<{ id: string }>(query)).map(({ id }) => id)
    return {
      defects: await ids('SELECT id FROM reported_defects WHERE sent'),
      submissions: await ids('SELECT id FROM submissions WHERE sent_at IS NOT NULL AND NOT in_fleet_data'),
    }
  }

  /**
   * Saves all pages of one sync, or nothing if it fails. What is in `sent` is part of the pages,
   * unless someone has already dealt with it, so the phone's own copy does not count any more.
   */
  async apply(pages: SyncReference[], syncedAt: Date, sent: Sent = { defects: [], submissions: [] }): Promise<void> {
    await this.transaction(async (db) => {
      for (const page of pages) {
        if (page.reset) await removeAll(db)
        await save(db, page)
      }
      await dropUnused(db)
      await db.runAsync('DELETE FROM reported_defects WHERE id IN (SELECT value FROM json_each(?))', JSON.stringify(sent.defects))
      await db.runAsync('UPDATE submissions SET in_fleet_data = 1 WHERE id IN (SELECT value FROM json_each(?))', JSON.stringify(sent.submissions))
      await db.runAsync(
        `INSERT INTO sync_state (id, cursor, synced_at) VALUES (1, ?, ?)
        ON CONFLICT (id) DO UPDATE SET cursor = excluded.cursor, synced_at = excluded.synced_at`,
        pages[pages.length - 1].cursor,
        syncedAt.toISOString(),
      )
    })
  }

  /** Forgets the fleet, but keeps the inspections that are not sent, and what they need. */
  async clear(): Promise<void> {
    await this.transaction(async (db) => {
      await removeAll(db)
      await dropUnused(db)
      await db.execAsync('DELETE FROM sync_state; DELETE FROM reported_defects WHERE sent')
    })
  }
}

async function removeAll(db: SQLiteDatabase): Promise<void> {
  await db.execAsync(`
    DELETE FROM sites;
    DELETE FROM vehicle_types;
    DELETE FROM tags;
    UPDATE vehicles SET removed = 1;
    UPDATE template_versions SET removed = 1;
  `)
}

// One statement for each kind of record: a call for each row would take seconds for a large fleet.
// SQLite needs the `WHERE true` to tell the two meanings of ON apart.
async function save(db: SQLiteDatabase, page: SyncReference): Promise<void> {
  await db.runAsync(
    `INSERT INTO sites (id, record) SELECT value->>'id', value FROM json_each(?) WHERE true
    ON CONFLICT (id) DO UPDATE SET record = excluded.record`,
    JSON.stringify(page.sites),
  )
  await db.runAsync(
    `INSERT INTO vehicle_types (id, record) SELECT value->>'id', value FROM json_each(?) WHERE true
    ON CONFLICT (id) DO UPDATE SET record = excluded.record`,
    JSON.stringify(page.vehicle_types),
  )
  await db.runAsync(
    `INSERT INTO vehicles (id, unit_number, record)
    SELECT value->>'id', value->>'unit_number', value FROM json_each(?) WHERE true
    ON CONFLICT (id) DO UPDATE SET unit_number = excluded.unit_number, record = excluded.record, removed = 0`,
    JSON.stringify(page.vehicles),
  )
  await db.runAsync(
    `INSERT INTO template_versions (id, vehicle_type_id, inspection_type, record)
    SELECT value->>'id', value->>'vehicle_type_id', value->>'inspection_type', value FROM json_each(?) WHERE true
    ON CONFLICT (id) DO UPDATE SET removed = 0`,
    JSON.stringify(page.template_versions),
  )
  await db.runAsync(
    `INSERT INTO tags (id, public_id_sha256, vehicle_id, zone_id)
    SELECT value->>'id', value->>'public_id_sha256', value->>'vehicle_id', value->>'zone_id' FROM json_each(?) WHERE true
    ON CONFLICT (id) DO UPDATE SET vehicle_id = excluded.vehicle_id, zone_id = excluded.zone_id`,
    JSON.stringify(page.tags),
  )
  const removed = JSON.stringify(page.removed_ids)
  await db.runAsync('DELETE FROM tags WHERE id IN (SELECT value FROM json_each(?))', removed)
  for (const table of ['vehicles', 'template_versions']) {
    await db.runAsync(`UPDATE ${table} SET removed = 1 WHERE id IN (SELECT value FROM json_each(?))`, removed)
  }
}

/** Deletes what was removed, unless an inspection on this phone still needs it. */
async function dropUnused(db: SQLiteDatabase): Promise<void> {
  await db.execAsync(`
    DELETE FROM vehicles WHERE removed AND id NOT IN (SELECT vehicle_id FROM inspections);
    DELETE FROM template_versions WHERE removed AND id NOT IN (SELECT template_version_id FROM inspections);
  `)
}
