// SPDX-License-Identifier: Apache-2.0
import type { DefectSeverity, SyncVehicle, VehicleStatus } from '../../api/client.gen'

/** A defect that a driver reported on this phone. */
export interface ReportedDefect {
  id: string
  vehicle_id: string
  zone_name: string
  component_name: string
  severity: DefectSeverity
  note: string
}

/** What the phone keeps of a vehicle. The status is null if an earlier version of the app saved it. */
export type SavedVehicle = Omit<SyncVehicle, 'vehicle_status'> & { vehicle_status: VehicleStatus | null }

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
