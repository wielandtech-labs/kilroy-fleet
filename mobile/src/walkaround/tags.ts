// SPDX-License-Identifier: Apache-2.0
import { CryptoDigestAlgorithm, digestStringAsync } from 'expo-crypto'
import type { TemplateVersion } from '../../api/client.gen'
import type { FleetDatabase } from '../fleet/database'

/** 128 bits in lower-case base32. Two bits of the last character are unused, and zero. */
const tagAddress = /^https?:\/\/[^\s?#]+\/t\/([a-z2-7]{25}[aeimquy4])(?:\?[^\s#]*)?$/

/** The public ID in the text of a tag, or null if the text is something else. The host does not matter. */
export function publicIdOf(raw: string): string | null {
  return tagAddress.exec(raw)?.[1] ?? null
}

/**
 * Whether the text has a one-time code, which only the chip of a secure tag adds to its address. The
 * phone has no keys, so only the server can tell whether the code is right.
 */
export function hasCode(raw: string): boolean {
  const query = raw.split('#')[0].split('?')[1] ?? ''
  const keys = query.split('&').map((pair) => pair.split('=')[0])
  return ['u', 'n', 'c'].every((key) => keys.includes(key))
}

/** Where a tag belongs, as far as this phone knows. */
export type TagPlace =
  | { kind: 'not_a_tag' }
  /** A tag that is new, retired or of another fleet. Only the server can tell. */
  | { kind: 'unknown' }
  | {
      kind: 'known'
      vehicleId: string
      zoneId: string
      /** Null if the vehicle is not on this phone, because it is retired. */
      unitNumber: string | null
      /** Null if no template on this phone has the zone. */
      zoneName: string | null
    }

/** Looks up the text that was read from a tag or its QR code. */
export async function findTag({ db }: FleetDatabase, raw: string): Promise<TagPlace> {
  const publicId = publicIdOf(raw)
  if (publicId === null) return { kind: 'not_a_tag' }
  const tag = await db.getFirstAsync<{ vehicle_id: string; zone_id: string; unit_number: string | null; type_id: string | null }>(
    `SELECT tags.vehicle_id, tags.zone_id, vehicles.unit_number, vehicles.record->>'type_id' AS type_id
    FROM tags LEFT JOIN vehicles ON vehicles.id = tags.vehicle_id AND NOT vehicles.removed
    WHERE public_id_sha256 = ?`,
    await digestStringAsync(CryptoDigestAlgorithm.SHA256, publicId),
  )
  if (tag === null) return { kind: 'unknown' }
  // Zones keep their ID in every template of a vehicle type.
  const versions = await db.getAllAsync<{ record: string }>(
    'SELECT record FROM template_versions WHERE vehicle_type_id = ? ORDER BY removed',
    tag.type_id ?? '',
  )
  const zone = versions
    .flatMap(({ record }) => (JSON.parse(record) as TemplateVersion).zones)
    .find(({ id }) => id === tag.zone_id)
  return {
    kind: 'known',
    vehicleId: tag.vehicle_id,
    zoneId: tag.zone_id,
    unitNumber: tag.unit_number,
    zoneName: zone?.name ?? null,
  }
}
