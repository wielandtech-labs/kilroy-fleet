// SPDX-License-Identifier: Apache-2.0
import type { Amendment, InspectionType, ReportReviewRecord, ReviewDefect } from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'
import type { KnownVehicle, ReportedDefect } from '../fleet/status'
import { text } from '../text'
import { newId } from './ids'

/** What an inspection that was signed on this phone said about a defect. The ID is of the defect that it became. */
export type LocalReportDefect = ReportedDefect

/** Without a revision, the server has not told this phone about the defect yet. */
export type SeenDefect = Pick<ReviewDefect, 'id' | 'zone_name' | 'component_name' | 'severity' | 'note' | 'certification'> & {
  revision: number | null
}

export interface SeenReport {
  id: string
  type: InspectionType
  completedAt: string
  defects: SeenDefect[]
  amendments: Amendment[]
}

/** What a driver sees before a pre-trip. */
export interface VehicleReview {
  /** When the phone last got data from the server. */
  syncedAt: string
  /** Null if there is none, and undefined if the phone does not know. */
  report: SeenReport | null | undefined
  /** Other defects that are certified and that no driver has reviewed since. */
  others: SeenDefect[]
}

/** What the driver signed, with what was on the screen. */
export interface SignedReview {
  seen: VehicleReview
  statement: string
}

const seen = ({ id, zone_name, component_name, severity, note, certification, revision }: ReviewDefect): SeenDefect => ({
  id,
  zone_name,
  component_name,
  severity,
  note,
  certification,
  revision,
})

/** The latest inspection of a vehicle that was signed on this phone and that the fleet data does not have yet. */
async function localReport({ db }: FleetDatabase, vehicleId: string) {
  return db.getFirstAsync<{ id: string; type: InspectionType; signedAt: string; report: string }>(
    `SELECT id, inspection_type AS type, signed_at AS signedAt, report FROM submissions
    WHERE kind = 'inspection' AND NOT in_fleet_data AND refusal IS NULL AND report IS NOT NULL AND record->>'vehicle_id' = ?
    ORDER BY signed_at DESC`,
    vehicleId,
  )
}

export async function loadReview(database: FleetDatabase, vehicle: KnownVehicle): Promise<VehicleReview> {
  const state = await database.db.getFirstAsync<{ synced_at: string }>('SELECT synced_at FROM sync_state')
  if (state === null) throw new Error('There is no fleet data')
  const { last_report: last, unreviewed_defects: unreviewed = [] } = vehicle
  const local = await localReport(database, vehicle.id)
  const review = { syncedAt: state.synced_at, report: last, others: unreviewed.map(seen) }
  const isLater = local !== null && (!last || (local.id !== last.inspection_id && Date.parse(local.signedAt) > Date.parse(last.completed_at)))
  if (!isLater) {
    if (!last) return { ...review, report: last }
    const { inspection_id: id, inspection_type: type, completed_at: completedAt, defects, amendments } = last
    return { ...review, report: { id, type, completedAt, defects: defects.map(seen), amendments } }
  }
  // The server's last report is then an earlier one. What was certified in it is still to be reviewed.
  const certified = [...(last?.defects ?? []).filter(({ status }) => status === 'resolved'), ...unreviewed].map(seen)
  const defects = (JSON.parse(local.report) as LocalReportDefect[]).map(({ id, zone_name, component_name, severity, note }): SeenDefect => {
    const known = certified.find((defect) => defect.id === id)
    const { certification = null, revision = null } = known ?? {}
    return { id, zone_name, component_name, severity, note, certification, revision }
  })
  return {
    ...review,
    report: { id: local.id, type: local.type, completedAt: local.signedAt, defects, amendments: [] },
    others: unique(certified).filter(({ id }) => !defects.some((defect) => defect.id === id)),
  }
}

/** Two reports in one inspection can be about the same defect. */
const unique = (defects: SeenDefect[]) => [...new Map(defects.map((defect) => [defect.id, defect])).values()]

/** Only a report that listed defects needs a signature. */
export const needsSignature = ({ report }: VehicleReview): boolean => !!report && report.defects.length > 0

/** The text that the driver signs. It says what they read, and nothing about the condition of the vehicle. */
export const reviewStatement = ({ unit_number: unit }: KnownVehicle): string => text('last_report.statement', { unit })

/**
 * Before a pre-trip, checks that the driver signed the review if it needs a signature, and puts it
 * in the queue. Call it inside `change`, so that no inspection starts without its review.
 */
export async function reviewBefore(
  database: FleetDatabase,
  user: string,
  walkaroundId: string,
  vehicle: KnownVehicle,
  signed: SignedReview | undefined,
): Promise<void> {
  const current = await loadReview(database, vehicle)
  if (!needsSignature(current)) return
  // What the driver saw must be what is signed.
  if (signed === undefined || signed.statement !== reviewStatement(vehicle) || JSON.stringify(signed.seen) !== JSON.stringify(current)) {
    throw new Error('The last report has to be reviewed')
  }
  const report = current.report!
  const record: ReportReviewRecord = {
    id: newId(),
    vehicle_id: vehicle.id,
    report_id: report.id,
    amendment_ids: report.amendments.map(({ id }) => id),
    defects: unique([...report.defects, ...current.others]).map(({ id, revision }) => ({ id, ...(revision !== null && { revision }) })),
    fleet_synced_at: current.syncedAt,
    signer_id: user,
    signed_at: new Date().toISOString(),
    statement: signed.statement,
  }
  await database.db.runAsync(
    `INSERT INTO submissions (id, kind, user_id, walkaround_id, inspection_type, unit_number, signed_at, record)
    VALUES (?, 'review', ?, ?, 'pre_trip', ?, ?, ?)`,
    record.id,
    user,
    walkaroundId,
    vehicle.unit_number,
    record.signed_at,
    JSON.stringify(record),
  )
}
