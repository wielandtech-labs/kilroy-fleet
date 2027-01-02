// SPDX-License-Identifier: Apache-2.0
import type { InspectionAnswer, InspectionRecord, InspectionType, NoScanReason, ZoneScan } from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'
import type { SavedPhoto } from '../photos/photos'
import { text } from '../text'
import { newId } from '../walkaround/ids'
import type { LocalReportDefect } from '../walkaround/lastReport'
import {
  loadWalkaround,
  printable,
  removeInspections,
  reportOf,
  stillThere,
  zoneState,
  type Answer,
  type Inspection,
  type Walkaround,
} from '../walkaround/walkaround'

/** A zone that needs a scan and has none that this phone could check. */
export interface UnverifiedZone {
  name: string
  /** Null if a tag was read that the phone does not know. The server can still accept it. */
  reason: NoScanReason | null
}

export function unverifiedZones({ version, scans }: Inspection): UnverifiedZone[] {
  const found: UnverifiedZone[] = []
  for (const zone of version.zones) {
    if (!zone.requires_scan) continue
    const here = scans.filter(({ zoneId }) => zoneId === zone.id)
    if (here.some(({ tagKnown }) => tagKnown)) continue
    const read = here.some(({ method }) => method !== 'none')
    found.push({ name: zone.name, reason: read ? null : (here.at(-1)?.reason ?? 'other') })
  }
  return found
}

export const isFinished = ({ inspections }: Walkaround): boolean =>
  inspections.every((inspection) => inspection.version.zones.every((zone) => zoneState(zone, inspection).done))

/** The text that the driver signs. It says what they did, and never that a vehicle is safe. */
export function statementFor({ type, inspections }: Walkaround): string {
  return text('review.statement', {
    type: text(`type.${type}`),
    units: inspections.map(({ vehicle }) => vehicle.unit_number).join(', '),
  })
}

const photoIds = (photos: SavedPhoto[]) => photos.map(({ id }) => id)

function answerRecord({ id, componentId, result, defectId, note, existingDefectId, noPhotoReason, photos }: Answer): InspectionAnswer {
  const answer = { id, component_id: componentId, result }
  if (result !== 'defect') return answer
  return {
    ...answer,
    defect: {
      id: defectId,
      note: printable(note),
      photo_ids: photoIds(photos),
      ...(photos.length === 0 && noPhotoReason !== null && { no_photo_reason: noPhotoReason }),
      ...(existingDefectId !== null && { existing_defect_id: existingDefectId }),
    },
  }
}

function recordOf(inspection: Inspection, signature: InspectionRecord['signature']): InspectionRecord {
  return {
    id: inspection.id,
    walkaround_id: inspection.walkaroundId,
    vehicle_id: inspection.vehicle.id,
    template_version_id: inspection.version.id,
    scans: inspection.scans.map(
      ({ id, zoneId, method, raw, reason, phoneTime, photos }): ZoneScan => ({
        id,
        zone_id: zoneId,
        method,
        ...(raw !== null && { raw }),
        ...(reason !== null && { reason }),
        phone_time: phoneTime,
        photo_ids: photoIds(photos),
      }),
    ),
    answers: [...inspection.answers.values()].map(answerRecord),
    signature,
  }
}

/** The defects of an inspection, for whoever inspects the vehicle before this phone has them from the server. */
async function saveDefects(database: FleetDatabase, inspection: Inspection): Promise<LocalReportDefect[]> {
  const found: LocalReportDefect[] = []
  for (const zone of inspection.version.zones) {
    for (const component of zone.components) {
      const answer = inspection.answers.get(component.id)
      if (answer?.result !== 'defect') continue
      const report = reportOf(inspection, zone, component, answer)
      const known = stillThere(inspection, answer)
      // The defect that was still there has been certified meanwhile, so the server makes a new one.
      if (known === undefined && answer.existingDefectId !== null) await database.saveReport(report)
      found.push({ ...report, id: known?.id ?? report.id, severity: known?.severity ?? report.severity })
    }
  }
  return found
}

/** The photos that a record names. Others belong to an answer that the driver changed later. */
function namedPhotos({ scans, answers }: Inspection): SavedPhoto[] {
  const defects = [...answers.values()].filter(({ result }) => result === 'defect')
  return [...scans, ...defects].flatMap(({ photos }) => photos)
}

/**
 * Signs every inspection of a walkaround and puts them in the queue, all or none. `statement` is
 * the text on the screen. Returns the IDs of photos that no record names, whose files can go.
 */
export async function signWalkaround(database: FleetDatabase, user: string, id: string, statement: string): Promise<string[]> {
  let unused: string[] = []
  await database.change(async (inside) => {
    const walkaround = await loadWalkaround(inside, user, id)
    // What the driver saw must be what is signed.
    if (walkaround === null || !isFinished(walkaround) || statementFor(walkaround) !== statement) {
      throw new Error('This walkaround cannot be signed')
    }
    const signedAt = new Date().toISOString()
    const named: string[] = []
    for (const inspection of walkaround.inspections) {
      const record = recordOf(inspection, { id: newId(), signer_id: user, signed_at: signedAt, statement })
      await addSubmission(inside, user, walkaround.type, inspection, record, await saveDefects(inside, inspection))
      for (const photo of namedPhotos(inspection)) {
        named.push(photo.id)
        await inside.db.runAsync(
          'INSERT INTO submission_photos (id, submission_id, sha256) VALUES (?, ?, ?)',
          photo.id,
          inspection.id,
          photo.sha256,
        )
      }
    }
    const all = await removeInspections(inside, user, { walkaroundId: id })
    unused = all.filter((photo) => !named.includes(photo))
  })
  return unused
}

async function addSubmission(
  { db }: FleetDatabase,
  user: string,
  type: InspectionType,
  { id, walkaroundId, vehicle }: Inspection,
  record: InspectionRecord,
  defects: LocalReportDefect[],
): Promise<void> {
  await db.runAsync(
    `INSERT INTO submissions (id, user_id, walkaround_id, inspection_type, unit_number, signed_at, record, report)
    VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
    id,
    user,
    walkaroundId,
    type,
    vehicle.unit_number,
    record.signature.signed_at,
    JSON.stringify(record),
    JSON.stringify(defects),
  )
}
