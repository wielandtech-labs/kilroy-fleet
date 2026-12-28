// SPDX-License-Identifier: Apache-2.0
import type { DefectSeverity, LastReport, ReviewDefect, SyncDefect, SyncVehicle, VehicleStatus } from '../../api/client.gen'

/** A defect that a driver reported on this phone. */
export interface ReportedDefect {
  id: string
  vehicle_id: string
  /** Null if an earlier version of the app saved it. */
  component_id: string | null
  zone_name: string
  component_name: string
  severity: DefectSeverity
  note: string
}

type Later = 'vehicle_status' | 'last_report' | 'unreviewed_defects'

/** What the phone keeps of a vehicle. If an earlier version of the app saved it, some of it is not known. */
export type SavedVehicle = Omit<SyncVehicle, Later> & {
  vehicle_status: VehicleStatus | null
  last_report?: LastReport | null
  unreviewed_defects?: ReviewDefect[]
}

/** A vehicle as the server last described it, with what was reported on this phone since. */
export interface KnownVehicle extends SavedVehicle {
  /** The server does not send its changes any more, so the rest can be out of date. */
  removed: boolean
  /** Defects that the server's data does not have yet. `vehicle_status` counts them. */
  reports: ReportedDefect[]
}

/**
 * Adds the phone's own reports to a vehicle. They can only make its status worse: when a repair
 * is certified or a hold is released, the phone learns it from the server.
 */
export function withReports(vehicle: SavedVehicle, reports: ReportedDefect[], removed = false): KnownVehicle {
  const known = new Set(vehicle.pending_defects.map(({ id }) => id))
  const added = reports.filter(({ id }) => !known.has(id))
  let status = vehicle.vehicle_status
  if (added.some(({ severity }) => severity === 'safety')) status = 'do_not_operate'
  else if (added.length > 0 && status !== 'do_not_operate') status = 'open_defects'
  return { ...vehicle, vehicle_status: status, reports: added, removed }
}

/** Every open defect of a vehicle. Those that were reported on this phone come first. */
export const openDefects = ({ reports, pending_defects }: KnownVehicle): (ReportedDefect | SyncDefect)[] => [...reports, ...pending_defects]
