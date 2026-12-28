// SPDX-License-Identifier: Apache-2.0
import { getRandomBytes } from 'expo-crypto'

/** A new UUIDv7: the time in milliseconds, then random bits. */
export function newId(now: number = Date.now()): string {
  const bytes = getRandomBytes(16)
  for (let i = 0; i < 6; i++) bytes[i] = Math.floor(now / 2 ** (8 * (5 - i))) % 256
  bytes[6] = 0x70 | (bytes[6] & 0x0f)
  bytes[8] = 0x80 | (bytes[8] & 0x3f)
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-')
}
