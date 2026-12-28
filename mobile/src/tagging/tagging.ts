// SPDX-License-Identifier: Apache-2.0
import { assignTag, getVehicle, listVehicleZones, lookUpTag, replaceTag, type Tag, type VehicleZone } from '../../api/client.gen'
import { ApiError, NoAnswerError } from '../server/send'
import type { Session } from '../session/session'
import { text } from '../text'
import { publicIdOf } from '../walkaround/tags'

/** A vehicle with its zones and tags, as the server has them now. The phone's own copy can be old. */
export interface TaggedVehicle {
  id: string
  unitNumber: string
  zones: VehicleZone[]
}

export async function loadTaggedVehicle(session: Session, id: string): Promise<TaggedVehicle> {
  const [vehicle, page] = await Promise.all([
    session.authorized((options) => getVehicle(id, options)),
    session.authorized((options) => listVehicleZones({ vehicle_id: id }, options)),
  ])
  return { id, unitNumber: vehicle.unit_number, zones: page.items[0]?.zones ?? [] }
}

/** Whether a template asks for a scan in the zone. */
export const needsTag = (zone: VehicleZone) => zone.in_use && zone.requires_scan

/** Whether the zone has a tag that works. */
export const hasTag = ({ tag }: VehicleZone) => tag !== undefined && tag.status !== 'damaged'

/** The next zone that still needs a tag. After the last zone, it starts again with the first. */
export function nextZone({ zones }: TaggedVehicle, after: string): VehicleZone | undefined {
  const at = zones.findIndex((zone) => zone.zone_id === after)
  return [...zones.slice(at + 1), ...zones.slice(0, at)].find((zone) => needsTag(zone) && !hasTag(zone))
}

/** The vehicle after a tag was put in one of its zones. The tag may come from another of them. */
export function withTag(vehicle: TaggedVehicle, zoneId: string, tag: Tag): TaggedVehicle {
  const zones = vehicle.zones.map((zone) => {
    if (zone.zone_id === zoneId) return { ...zone, tag }
    return zone.tag?.id === tag.id ? { ...zone, tag: undefined } : zone
  })
  return { ...vehicle, zones }
}

/** The start of the public ID, as printed on the label. */
export const tagCode = ({ public_id }: Tag) => `${public_id.slice(0, 4)} ${public_id.slice(4, 8)}`

/** A tag that can go in the zone. `from` is where it would be taken away. */
export interface UsableTag {
  raw: string
  tag: Tag
  from: { unitNumber: string; zoneName: string } | null
}

/** Finds out what was scanned. A text says why the tag cannot be used in this zone. */
export async function lookUp(session: Session, vehicleId: string, zoneId: string, raw: string): Promise<UsableTag | string> {
  if (publicIdOf(raw) === null) return text('tag.not_a_tag')
  let tag: Tag
  try {
    tag = await session.authorized((options) => lookUpTag({ address: raw }, options))
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return text('tagging.unknown')
    throw error
  }
  const code = tagCode(tag)
  if (tag.status === 'retired' || tag.status === 'damaged') return text(`tagging.${tag.status}`, { code })
  const place = tag.assignment
  if (place === undefined) return { raw, tag, from: null }
  if (place.vehicle_id === vehicleId && place.zone_id === zoneId) return text('tagging.already_here', { code })
  const other = await loadTaggedVehicle(session, place.vehicle_id)
  const zoneName = other.zones.find((zone) => zone.zone_id === place.zone_id)?.name ?? ''
  return { raw, tag, from: { unitNumber: other.unitNumber, zoneName } }
}

/**
 * Puts a tag in a zone, and retires the one that is there. `zone` and `found` are what the admin
 * saw. If either has changed since, nothing is saved and the result is null, because the admin
 * agreed to something else. It is safe to repeat after a lost answer.
 */
export async function putTag(
  session: Session,
  vehicleId: string,
  zone: VehicleZone,
  { raw, tag: seen }: UsableTag,
  reason: string,
): Promise<Tag | null> {
  const [tag, vehicle] = await Promise.all([
    session.authorized((options) => lookUpTag({ address: raw }, options)),
    loadTaggedVehicle(session, vehicleId),
  ])
  const place = tag.assignment
  if (place?.vehicle_id === vehicleId && place.zone_id === zone.zone_id) return tag
  const current = vehicle.zones.find(({ zone_id }) => zone_id === zone.zone_id)?.tag
  if (current?.id !== zone.tag?.id || place?.id !== seen.assignment?.id) return null
  const move = place !== undefined
  try {
    return await session.authorized((options) =>
      current === undefined
        ? assignTag(tag.id, { vehicle_id: vehicleId, zone_id: zone.zone_id, move }, options)
        : replaceTag(current.id, { new_tag_id: tag.id, reason, move }, options),
    )
  } catch (error) {
    if (error instanceof ApiError && error.status === 409) return null
    throw error
  }
}

/** Says why a request failed. */
export function describeProblem(error: unknown): string {
  if (error instanceof NoAnswerError) return text('tagging.no_connection')
  if (error instanceof ApiError && error.status === 403) return text('tagging.not_admin')
  return text('something_wrong')
}
