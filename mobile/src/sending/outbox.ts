// SPDX-License-Identifier: Apache-2.0
import type { InspectionRecord, InspectionType, ReportReviewRecord, UnsentReport } from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'
import type { SavedPhoto } from '../photos/photos'
import { newId } from '../walkaround/ids'

/** Why something will not be accepted, however often it is sent. */
export interface Refusal {
  /** Of the server's answer, or null if the phone found the problem itself. */
  status: number | null
  code: string
  detail?: string
  at: string
}

export interface OutboxPhoto extends SavedPhoto {
  sentAt: string | null
  refusal: Refusal | null
}

interface Submission {
  id: string
  walkaroundId: string
  type: InspectionType
  unitNumber: string
  signedAt: string
  /** When the server had the record. Photos can still be missing then. */
  sentAt: string | null
  refusal: Refusal | null
  /** Those whose files are still on the phone. */
  photos: OutboxPhoto[]
}

/** One signed inspection, or one signed review of a vehicle's last report. */
export type OutboxItem = Submission &
  ({ kind: 'inspection'; record: InspectionRecord } | { kind: 'review'; record: ReportReviewRecord })

export type ItemState = 'waiting' | 'sent' | 'attention'

/** `sending` is not here, because after a restart nothing is being sent. */
export function itemState({ sentAt, refusal, photos }: OutboxItem): ItemState {
  if (refusal !== null) return 'attention'
  if (sentAt === null || photos.some((photo) => photo.sentAt === null && photo.refusal === null)) return 'waiting'
  return photos.some((photo) => photo.refusal !== null) ? 'attention' : 'sent'
}

type Json<T> = { [K in keyof T]: T[K] extends string | null ? T[K] : string | null }

/** The signed inspections and reviews of one driver, or of everyone who used this phone. The latest comes first. */
export async function loadOutbox({ db }: FleetDatabase, user: string | null): Promise<OutboxItem[]> {
  const rows = await db.getAllAsync<Json<Omit<Submission, 'photos'>> & { kind: string; record: string }>(
    `SELECT id, kind, walkaround_id AS walkaroundId, inspection_type AS type, unit_number AS unitNumber,
      signed_at AS signedAt, record, sent_at AS sentAt, refusal
    FROM submissions WHERE ? IS NULL OR user_id = ? ORDER BY signed_at DESC, rowid`,
    user,
    user,
  )
  const photos = await db.getAllAsync<Json<OutboxPhoto> & { submission: string }>(
    'SELECT id, submission_id AS submission, sha256, sent_at AS sentAt, refusal FROM submission_photos ORDER BY id',
  )
  const refusal = (json: string | null) => (json === null ? null : (JSON.parse(json) as Refusal))
  return rows.map((row) => ({
    ...row,
    // Each kind is saved with its own kind of record.
    ...({ kind: row.kind, record: JSON.parse(row.record) } as Pick<OutboxItem, 'kind' | 'record'> as OutboxItem),
    refusal: refusal(row.refusal),
    photos: photos
      .filter(({ submission }) => submission === row.id)
      .map((photo) => ({ id: photo.id, sha256: photo.sha256, sentAt: photo.sentAt, refusal: refusal(photo.refusal) })),
  }))
}

export interface Unsent {
  waiting: number
  attention: number
}

/** Counts what the server does not have completely. */
export async function countUnsent(database: FleetDatabase, user: string | null): Promise<Unsent> {
  const states = (await loadOutbox(database, user)).map(itemState)
  const count = (wanted: ItemState) => states.filter((state) => state === wanted).length
  return { waiting: count('waiting'), attention: count('attention') }
}

/** More would not tell a manager more. */
const maxHeld = 200

/** What the server does not have completely, of everyone who used this phone. The earliest signed comes first. */
export async function loadHeld({ db }: FleetDatabase): Promise<UnsentReport[]> {
  const rows = await db.getAllAsync<Omit<UnsentReport, 'photo_ids' | 'refusal'> & { photo_ids: string; refusal: string | null }>(
    `SELECT id, kind, user_id AS driver_id, unit_number, signed_at,
      (SELECT json_group_array(photo.id) FROM submission_photos AS photo WHERE photo.submission_id = submissions.id AND photo.sent_at IS NULL) AS photo_ids,
      coalesce(refusal, (SELECT photo.refusal FROM submission_photos AS photo WHERE photo.submission_id = submissions.id AND photo.refusal IS NOT NULL)) AS refusal
    FROM submissions
    WHERE sent_at IS NULL OR EXISTS (SELECT 1 FROM submission_photos AS photo WHERE photo.submission_id = submissions.id AND photo.sent_at IS NULL)
    ORDER BY signed_at, id LIMIT ?`,
    maxHeld,
  )
  return rows.map(({ photo_ids, refusal, ...row }) => ({
    ...row,
    photo_ids: JSON.parse(photo_ids) as string[],
    ...(refusal !== null && { refusal: (JSON.parse(refusal) as Refusal).code }),
  }))
}

/** The ID of this phone on this server. */
export async function phoneId({ db }: FleetDatabase): Promise<string> {
  await db.runAsync('INSERT OR IGNORE INTO this_phone (id) VALUES (?)', newId())
  return (await db.getFirstAsync<{ id: string }>('SELECT id FROM this_phone'))!.id
}

export async function savePhotoResult({ db }: FleetDatabase, id: string, refusal: Refusal | null): Promise<void> {
  await db.runAsync(
    'UPDATE submission_photos SET sent_at = ?, refusal = ? WHERE id = ?',
    refusal === null ? new Date().toISOString() : null,
    refusal === null ? null : JSON.stringify(refusal),
    id,
  )
}

export async function saveRefusal({ db }: FleetDatabase, id: string, refusal: Refusal): Promise<void> {
  await db.runAsync('UPDATE submissions SET refusal = ? WHERE id = ?', JSON.stringify(refusal), id)
}

/** Notes that the server has a record. The next sync can then replace the phone's copy of its defects. */
export async function saveSent(database: FleetDatabase, item: OutboxItem): Promise<void> {
  await database.change(async (inside) => {
    await inside.db.runAsync('UPDATE submissions SET sent_at = ? WHERE id = ?', new Date().toISOString(), item.id)
    if (item.kind === 'review') return
    await inside.markSent(item.record.answers.flatMap(({ defect }) => (defect === undefined ? [] : [defect.id])))
  })
}

/** Lets the queue try again what the server refused, such as after an admin changed something. */
export async function clearRefusals(database: FleetDatabase, id: string): Promise<void> {
  await database.change(async ({ db }) => {
    await db.runAsync('UPDATE submissions SET refusal = NULL WHERE id = ?', id)
    await db.runAsync('UPDATE submission_photos SET refusal = NULL WHERE submission_id = ?', id)
  })
}

/** The photos that the server has together with their record, so that the phone does not need them. */
export async function finishedPhotos({ db }: FleetDatabase): Promise<string[]> {
  const rows = await db.getAllAsync<{ id: string }>(
    `SELECT submission_photos.id FROM submission_photos JOIN submissions ON submissions.id = submission_id
    WHERE submission_photos.sent_at IS NOT NULL AND submissions.sent_at IS NOT NULL`,
  )
  return rows.map(({ id }) => id)
}

/** How long something stays in the list after it was sent. */
const keepSentMs = 7 * 24 * 60 * 60_000

/** Forgets photos whose files are deleted, and what was sent a while ago. Never touches unsent work. */
export async function forgetSent(database: FleetDatabase, photos: string[]): Promise<void> {
  await database.change(async ({ db }) => {
    await db.runAsync('DELETE FROM submission_photos WHERE id IN (SELECT value FROM json_each(?))', JSON.stringify(photos))
    await db.runAsync(
      `DELETE FROM submissions WHERE sent_at < ? AND refusal IS NULL AND id NOT IN (SELECT submission_id FROM submission_photos)`,
      new Date(Date.now() - keepSentMs).toISOString(),
    )
  })
}
