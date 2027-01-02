// SPDX-License-Identifier: Apache-2.0
import type {
  AnswerResult,
  InspectionType,
  NoPhotoReason,
  NoScanReason,
  ScanMethod,
  Site,
  TemplateComponent,
  TemplateVersion,
  TemplateZone,
  VehicleType,
} from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'
import { openDefects, type KnownVehicle, type ReportedDefect } from '../fleet/status'
import type { SavedPhoto } from '../photos/photos'
import { newId } from './ids'
import { reviewBefore, type SignedReview } from './lastReport'

export const maxTrailers = 3

/** What a scanner read, before anyone decides what it means. */
export interface TagReading {
  method: Exclude<ScanMethod, 'none'>
  /** The whole text, whatever it is. The server judges it. */
  raw: string
  phoneTime: Date
}

export interface Scan {
  id: string
  zoneId: string
  method: ScanMethod
  raw: string | null
  reason: NoScanReason | null
  /** By the phone's clock, in RFC 3339. */
  phoneTime: string
  tagKnown: boolean
  photos: SavedPhoto[]
}

export interface Answer {
  id: string
  componentId: string
  result: AnswerResult
  /** These only count while the result is `defect`. */
  defectId: string
  note: string
  /** The defect that the driver says is still there, or null for a new problem. */
  existingDefectId: string | null
  /** Why the driver took no photo. It only counts while there is none. */
  noPhotoReason: NoPhotoReason | null
  photos: SavedPhoto[]
}

export interface Inspection {
  id: string
  walkaroundId: string
  vehicle: KnownVehicle
  typeName: string
  /** Whether its type can have trailers. */
  canTow: boolean
  version: TemplateVersion
  /** The oldest comes first. */
  scans: Scan[]
  answers: Map<string, Answer>
}

export interface Walkaround {
  id: string
  type: InspectionType
  /** The vehicle that the walkaround started with comes first. */
  inspections: Inspection[]
}

/** A vehicle with what a driver needs to know before inspecting it. */
export interface Candidate {
  vehicle: KnownVehicle
  typeName: string
  /** Whether its type can be added to a walkaround as a trailer. */
  canBeTowed: boolean
  siteName: string
  /** The inspections of its type, and whether each has a checklist on this phone. */
  inspections: { type: InspectionType; ready: boolean }[]
}

/** Text that was pasted can have characters that nobody sees, and that the server refuses. */
export const printable = (value: string): string => value.replace(/[^\P{Cc}\r\n\t]/gu, '').trim()

export function isAnswered(component: TemplateComponent, answer: Answer | undefined): boolean {
  if (answer === undefined) return false
  if (answer.result !== 'defect') return true
  return printable(answer.note) !== '' && (!component.defect_needs_photo || answer.photos.length > 0 || answer.noPhotoReason !== null)
}

/** Whether the checklist can be opened: a failed scan counts too, once the driver gave a reason. */
export function isOpen(zone: TemplateZone, { scans }: Inspection): boolean {
  return !zone.requires_scan || scans.some(({ zoneId }) => zoneId === zone.id)
}

export function zoneState(zone: TemplateZone, inspection: Inspection): { done: boolean; defects: number } {
  const answerTo = ({ id }: TemplateComponent) => inspection.answers.get(id)
  return {
    done: isOpen(zone, inspection) && zone.components.every((component) => isAnswered(component, answerTo(component))),
    defects: zone.components.filter((component) => answerTo(component)?.result === 'defect').length,
  }
}

async function currentVersion({ db }: FleetDatabase, vehicleTypeId: string, type: InspectionType): Promise<string | null> {
  const row = await db.getFirstAsync<{ id: string }>(
    `SELECT id FROM template_versions WHERE vehicle_type_id = ? AND inspection_type = ? AND NOT removed
    ORDER BY record->>'number' DESC`,
    vehicleTypeId,
    type,
  )
  return row?.id ?? null
}

async function vehicleType({ db }: FleetDatabase, id: string): Promise<VehicleType | null> {
  const row = await db.getFirstAsync<{ record: string }>('SELECT record FROM vehicle_types WHERE id = ?', id)
  return row === null ? null : (JSON.parse(row.record) as VehicleType)
}

/** Null if the vehicle cannot be inspected any more. */
export async function loadCandidate(database: FleetDatabase, vehicleId: string): Promise<Candidate | null> {
  const vehicle = await database.vehicle(vehicleId)
  if (vehicle === null || vehicle.removed) return null
  const type = await vehicleType(database, vehicle.type_id)
  const site = await database.db.getFirstAsync<{ record: string }>('SELECT record FROM sites WHERE id = ?', vehicle.site_id)
  const inspections: Candidate['inspections'] = []
  for (const one of type?.inspection_types ?? []) {
    inspections.push({ type: one, ready: (await currentVersion(database, vehicle.type_id, one)) !== null })
  }
  return {
    vehicle,
    typeName: type?.name ?? '',
    canBeTowed: type?.can_be_towed ?? false,
    siteName: site === null ? '' : (JSON.parse(site.record) as Site).name,
    inspections,
  }
}

/** Keeps the scan that a driver starts with, and returns its ID. Only the latest one is of use. */
export async function saveStartingScan(
  database: FleetDatabase,
  user: string,
  place: { vehicleId: string; zoneId: string },
  { method, raw, phoneTime }: TagReading,
): Promise<string> {
  const id = newId(phoneTime.getTime())
  await database.change(async ({ db }) => {
    await db.runAsync('DELETE FROM starting_scans WHERE user_id = ?', user)
    await db.runAsync(
      'INSERT INTO starting_scans (id, user_id, vehicle_id, zone_id, method, raw, phone_time) VALUES (?, ?, ?, ?, ?, ?, ?)',
      id,
      user,
      place.vehicleId,
      place.zoneId,
      method,
      raw,
      phoneTime.toISOString(),
    )
  })
  return id
}

/** Whether the driver really scanned: the ID can also come from a link. */
export async function hasStartingScan({ db }: FleetDatabase, user: string, id: string): Promise<boolean> {
  return (await db.getFirstAsync('SELECT id FROM starting_scans WHERE id = ? AND user_id = ?', id, user)) !== null
}

interface NewInspection {
  user: string
  vehicleId: string
  /** The scan that the driver chose the vehicle with. It counts for its zone. */
  scanId?: string
  /** What the driver signed before this pre-trip. Needed if the last report listed defects. */
  review?: SignedReview
}

async function addInspection(
  database: FleetDatabase,
  walkaroundId: string,
  type: InspectionType,
  { user, vehicleId, scanId, review }: NewInspection,
): Promise<void> {
  const { db } = database
  const vehicle = await database.vehicle(vehicleId)
  const versionId = vehicle === null || vehicle.removed ? null : await currentVersion(database, vehicle.type_id, type)
  if (versionId === null) throw new Error('This vehicle cannot be inspected')
  if (type === 'pre_trip') await reviewBefore(database, user, walkaroundId, vehicle!, review)
  const id = newId()
  await db.runAsync(
    'INSERT INTO inspections (id, user_id, vehicle_id, template_version_id, walkaround_id) VALUES (?, ?, ?, ?, ?)',
    id,
    user,
    vehicleId,
    versionId,
    walkaroundId,
  )
  // The tag can be in a zone that only another inspection of this vehicle has.
  await db.runAsync(
    `INSERT INTO zone_scans (id, inspection_id, zone_id, method, raw, phone_time, tag_known)
    SELECT id, ?, zone_id, method, raw, phone_time, 1 FROM starting_scans
    WHERE id = ? AND user_id = ? AND vehicle_id = ? AND zone_id IN
      (SELECT zone.value->>'id' FROM template_versions, json_each(record, '$.zones') AS zone WHERE template_versions.id = ?)`,
    id,
    scanId ?? '',
    user,
    vehicleId,
    versionId,
  )
  await db.runAsync('DELETE FROM starting_scans WHERE user_id = ?', user)
}

/** Starts a walkaround with its first vehicle, and returns its ID. */
export async function startWalkaround(database: FleetDatabase, type: InspectionType, first: NewInspection): Promise<string> {
  const id = newId()
  await database.change(async (inside) => {
    await inside.db.runAsync('INSERT INTO walkarounds (id, user_id, inspection_type) VALUES (?, ?, ?)', id, first.user, type)
    await addInspection(inside, id, type, first)
  })
  return id
}

export async function addTrailer(database: FleetDatabase, walkaroundId: string, trailer: NewInspection): Promise<void> {
  await database.change(async (inside) => {
    const walkaround = await loadWalkaround(inside, trailer.user, walkaroundId)
    if (walkaround === null || trailerProblem(walkaround, trailer.vehicleId) !== null) throw new Error('This trailer cannot be added')
    await addInspection(inside, walkaroundId, walkaround.type, trailer)
  })
}

/** Why a vehicle cannot be added to a walkaround, or null if it can. */
export function trailerProblem({ inspections }: Walkaround, vehicleId: string): 'already_there' | 'too_many' | null {
  if (inspections.some(({ vehicle }) => vehicle.id === vehicleId)) return 'already_there'
  return inspections.length > maxTrailers ? 'too_many' : null
}

interface InspectionRow {
  id: string
  walkaround_id: string
  vehicle_id: string
  version: string
  type_name: string | null
  can_tow: number | null
}

async function readInspection(database: FleetDatabase, row: InspectionRow): Promise<Inspection> {
  const { db } = database
  const vehicle = (await database.vehicle(row.vehicle_id))!
  const photos = await db.getAllAsync<SavedPhoto & { owner: string }>(
    `SELECT photos.id, sha256, coalesce(scan_id, answer_id) AS owner FROM photos
    LEFT JOIN zone_scans ON zone_scans.id = scan_id LEFT JOIN answers ON answers.id = answer_id
    WHERE coalesce(zone_scans.inspection_id, answers.inspection_id) = ? ORDER BY photos.id`,
    row.id,
  )
  const photosOf = (owner: string) => photos.filter((photo) => photo.owner === owner).map(({ id, sha256 }) => ({ id, sha256 }))
  const scans = await db.getAllAsync<Omit<Scan, 'tagKnown' | 'photos'> & { tag_known: number }>(
    `SELECT id, zone_id AS zoneId, method, raw, reason, phone_time AS phoneTime, tag_known
    FROM zone_scans WHERE inspection_id = ? ORDER BY rowid`,
    row.id,
  )
  const answers = await db.getAllAsync<Omit<Answer, 'photos'>>(
    `SELECT id, component_id AS componentId, result, defect_id AS defectId, note,
      existing_defect_id AS existingDefectId, no_photo_reason AS noPhotoReason FROM answers WHERE inspection_id = ?`,
    row.id,
  )
  return {
    id: row.id,
    walkaroundId: row.walkaround_id,
    vehicle,
    typeName: row.type_name ?? '',
    canTow: row.can_tow === 1,
    version: JSON.parse(row.version) as TemplateVersion,
    scans: scans.map(({ tag_known, ...scan }) => ({ ...scan, tagKnown: tag_known === 1, photos: photosOf(scan.id) })),
    answers: new Map(answers.map((answer) => [answer.componentId, { ...answer, photos: photosOf(answer.id) }])),
  }
}

const selectInspections = `SELECT inspections.id, walkaround_id, vehicle_id, template_versions.record AS version,
    vehicle_types.record->>'name' AS type_name, vehicle_types.record->>'can_tow' AS can_tow
  FROM inspections JOIN template_versions ON template_versions.id = template_version_id
  LEFT JOIN vehicle_types ON vehicle_types.id = template_versions.vehicle_type_id`

export async function loadInspection(database: FleetDatabase, user: string, id: string): Promise<Inspection | null> {
  const row = await database.db.getFirstAsync<InspectionRow>(
    `${selectInspections} WHERE inspections.id = ? AND user_id = ? AND walkaround_id IS NOT NULL`,
    id,
    user,
  )
  return row === null ? null : readInspection(database, row)
}

export async function loadWalkaround(database: FleetDatabase, user: string, id: string): Promise<Walkaround | null> {
  const { db } = database
  const row = await db.getFirstAsync<{ inspection_type: InspectionType }>(
    'SELECT inspection_type FROM walkarounds WHERE id = ? AND user_id = ?',
    id,
    user,
  )
  if (row === null) return null
  const inspections: Inspection[] = []
  for (const inspection of await db.getAllAsync<InspectionRow>(
    `${selectInspections} WHERE walkaround_id = ? ORDER BY inspections.rowid`,
    id,
  )) {
    inspections.push(await readInspection(database, inspection))
  }
  // It may have been deleted between the two queries.
  return inspections.length === 0 ? null : { id, type: row.inspection_type, inspections }
}

export interface WalkaroundSummary {
  id: string
  type: InspectionType
  unitNumbers: string[]
}

/** The driver's walkarounds on this phone. The newest comes first. */
export async function loadWalkarounds({ db }: FleetDatabase, user: string): Promise<WalkaroundSummary[]> {
  const rows = await db.getAllAsync<{ id: string; type: InspectionType; unit_number: string }>(
    `SELECT walkarounds.id, inspection_type AS type, unit_number
    FROM walkarounds JOIN inspections ON walkaround_id = walkarounds.id JOIN vehicles ON vehicles.id = vehicle_id
    WHERE walkarounds.user_id = ? ORDER BY walkarounds.rowid DESC, inspections.rowid`,
    user,
  )
  const found = new Map<string, WalkaroundSummary>()
  for (const { id, type, unit_number } of rows) {
    const summary = found.get(id) ?? { id, type, unitNumbers: [] }
    summary.unitNumbers.push(unit_number)
    found.set(id, summary)
  }
  return [...found.values()]
}

/** Records that a tag was read in a zone. */
export async function saveScan(
  { db }: FleetDatabase,
  inspectionId: string,
  zoneId: string,
  { method, raw, phoneTime }: TagReading,
  tagKnown: boolean,
): Promise<void> {
  await db.runAsync(
    'INSERT INTO zone_scans (id, inspection_id, zone_id, method, raw, phone_time, tag_known) VALUES (?, ?, ?, ?, ?, ?, ?)',
    newId(phoneTime.getTime()),
    inspectionId,
    zoneId,
    method,
    raw,
    phoneTime.toISOString(),
    tagKnown ? 1 : 0,
  )
}

/** Records why a zone could not be scanned, and returns the ID for its photo. */
export async function saveFailedScan(
  { db }: FleetDatabase,
  inspectionId: string,
  zoneId: string,
  reason: NoScanReason,
): Promise<string> {
  const now = new Date()
  const id = newId(now.getTime())
  await db.runAsync(
    `INSERT INTO zone_scans (id, inspection_id, zone_id, method, reason, phone_time, tag_known) VALUES (?, ?, ?, 'none', ?, ?, 0)`,
    id,
    inspectionId,
    zoneId,
    reason,
    now.toISOString(),
  )
  return id
}

/** The open defects that an answer can be about, apart from the one that it reports itself. */
export function alreadyReported({ vehicle }: Inspection, component: TemplateComponent, answer: Answer | undefined) {
  return openDefects(vehicle).filter(
    ({ id, component_id, severity }) =>
      id !== answer?.defectId &&
      (component_id === component.id ||
        // One without a component may be about anything. The server would not take a safety problem as a minor one.
        (component_id === null && answer?.result === 'defect' && (severity === 'safety' || component.default_severity === 'minor'))),
  )
}

/** The open defect that the driver says is still there. Undefined if there is none, or it is not open any more. */
export const stillThere = ({ vehicle }: Inspection, answer: Answer) =>
  answer.result === 'defect' ? openDefects(vehicle).find(({ id }) => id === answer.existingDefectId) : undefined

export const reportOf = (
  { vehicle }: Inspection,
  zone: TemplateZone,
  component: TemplateComponent,
  { defectId, note }: Pick<Answer, 'defectId' | 'note'>,
): ReportedDefect => ({
  id: defectId,
  vehicle_id: vehicle.id,
  component_id: component.id,
  zone_name: zone.name,
  component_name: component.name,
  severity: component.default_severity,
  note: note.trim(),
})

export type AnswerChange =
  | { result: AnswerResult }
  | { note: string }
  | { noPhotoReason: NoPhotoReason }
  /** The driver says that a defect is still there. The note only counts if there is none yet. */
  | { stillThere: string; note: string }
  /** It is another problem after all. */
  | { stillThere: null }

/**
 * Saves an answer or a part of it. A new defect with a note also counts for the status of the
 * vehicle. One that is still there counts already.
 */
export async function saveAnswer(
  database: FleetDatabase,
  inspection: Inspection,
  zone: TemplateZone,
  component: TemplateComponent,
  change: AnswerChange,
): Promise<void> {
  const { id: inspectionId } = inspection
  await database.change(async (inside) => {
    const { db } = inside
    if ('result' in change) {
      await db.runAsync(
        `INSERT INTO answers (id, inspection_id, component_id, result, defect_id) VALUES (?, ?, ?, ?, ?)
        ON CONFLICT (inspection_id, component_id) DO UPDATE SET result = excluded.result`,
        newId(),
        inspectionId,
        component.id,
        change.result,
        newId(),
      )
    } else if ('stillThere' in change && change.stillThere !== null) {
      await db.runAsync(
        `INSERT INTO answers (id, inspection_id, component_id, result, defect_id, existing_defect_id, note)
        VALUES (?, ?, ?, 'defect', ?, ?, ?)
        ON CONFLICT (inspection_id, component_id) DO UPDATE SET result = 'defect',
          existing_defect_id = excluded.existing_defect_id, note = iif(trim(note) = '', excluded.note, note)`,
        newId(),
        inspectionId,
        component.id,
        newId(),
        change.stillThere,
        change.note,
      )
    } else if ('stillThere' in change) {
      await db.runAsync(
        'UPDATE answers SET existing_defect_id = NULL WHERE inspection_id = ? AND component_id = ?',
        inspectionId,
        component.id,
      )
    } else if ('noPhotoReason' in change) {
      await db.runAsync(
        'UPDATE answers SET no_photo_reason = ? WHERE inspection_id = ? AND component_id = ?',
        change.noPhotoReason,
        inspectionId,
        component.id,
      )
    } else {
      await db.runAsync(
        'UPDATE answers SET note = ? WHERE inspection_id = ? AND component_id = ?',
        change.note,
        inspectionId,
        component.id,
      )
    }
    const answer = await db.getFirstAsync<Pick<Answer, 'result' | 'defectId' | 'note' | 'existingDefectId'>>(
      `SELECT result, defect_id AS defectId, note, existing_defect_id AS existingDefectId FROM answers WHERE inspection_id = ? AND component_id = ?`,
      inspectionId,
      component.id,
    )
    // The driver may have deleted the inspection while this was waiting.
    if (answer === null) return
    const isNew = answer.result === 'defect' && answer.existingDefectId === null && answer.note.trim() !== ''
    if (!isNew) return inside.removeReport(answer.defectId)
    await inside.saveReport(reportOf(inspection, zone, component, answer))
  })
}

/** What a photo shows: a zone that could not be scanned, or a defect. */
export type PhotoOwner = { scanId: string } | { answerId: string }

/** Saves a photo. If the driver had given a reason for having none, that is gone. */
export async function addPhoto(database: FleetDatabase, { id, sha256 }: SavedPhoto, owner: PhotoOwner): Promise<void> {
  const [column, ownerId] = 'scanId' in owner ? ['scan_id', owner.scanId] : ['answer_id', owner.answerId]
  await database.change(async ({ db }) => {
    await db.runAsync(`INSERT INTO photos (id, sha256, ${column}) VALUES (?, ?, ?)`, id, sha256, ownerId)
    if ('answerId' in owner) await db.runAsync('UPDATE answers SET no_photo_reason = NULL WHERE id = ?', ownerId)
  })
}

export async function removePhoto({ db }: FleetDatabase, id: string): Promise<void> {
  await db.runAsync('DELETE FROM photos WHERE id = ?', id)
}

type Which = { inspectionId: string } | { walkaroundId: string }

/**
 * Deletes one inspection, or a whole walkaround, that the driver does not want to finish. Returns
 * the IDs of its photos, whose files can then go too.
 */
export async function deleteInspections(database: FleetDatabase, user: string, which: Which): Promise<string[]> {
  let photos: string[] = []
  await database.change(async (inside) => {
    const [condition, values] = conditionFor(user, which)
    const defects = await inside.db.getAllAsync<{ defect_id: string }>(
      `SELECT defect_id FROM answers WHERE inspection_id IN (SELECT id FROM inspections WHERE ${condition})`,
      ...values,
    )
    for (const { defect_id } of defects) await inside.removeReport(defect_id)
    photos = await removeInspections(inside, user, which)
  })
  return photos
}

const conditionFor = (user: string, which: Which): [string, string[]] =>
  'inspectionId' in which ? ['id = ? AND user_id = ?', [which.inspectionId, user]] : ['walkaround_id = ? AND user_id = ?', [which.walkaroundId, user]]

/**
 * Takes inspections out of the tables for unfinished ones, but leaves the defects that the driver
 * reported. Call it inside `change`. Returns the IDs of the photos.
 */
export async function removeInspections({ db }: FleetDatabase, user: string, which: Which): Promise<string[]> {
  const [condition, values] = conditionFor(user, which)
  const wanted = `SELECT id FROM inspections WHERE ${condition}`
  const photos = await db.getAllAsync<{ id: string }>(
    `SELECT id FROM photos WHERE scan_id IN (SELECT id FROM zone_scans WHERE inspection_id IN (${wanted}))
    OR answer_id IN (SELECT id FROM answers WHERE inspection_id IN (${wanted}))`,
    ...values,
    ...values,
  )
  await db.runAsync(`DELETE FROM inspections WHERE ${condition}`, ...values)
  await db.runAsync(
    'DELETE FROM walkarounds WHERE user_id = ? AND id NOT IN (SELECT walkaround_id FROM inspections WHERE walkaround_id IS NOT NULL)',
    user,
  )
  return photos.map(({ id }) => id)
}
