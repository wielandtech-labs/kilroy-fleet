// SPDX-License-Identifier: Apache-2.0
import * as Crypto from 'expo-crypto'

/**
 * Lets the phone accept a PIN without a connection. A short PIN can be found from its hash by
 * trying them all, so what protects it is the phone's keychain and the limit on tries.
 */
export interface PinCheck {
  salt: string
  hash: string
  /** When the server last accepted the PIN, in milliseconds. */
  acceptedAt: number
  /** For how long the org lets a driver sign in without a connection after that. */
  offlineDays: number
  /** Wrong tries in a row without a connection. */
  failures: number
}

const maxFailures = 5
const dayMs = 24 * 60 * 60_000
/** The phone can correct its clock a little after a sign-in. */
const clockSlackMs = 5 * 60_000

/** The phone cannot let a driver in by itself. */
export class OfflinePinError extends Error {
  constructor(readonly reason: 'wrong' | 'needs_connection') {
    super(`The PIN was not accepted without a connection: ${reason}`)
  }
}

const hex = (bytes: Uint8Array) => Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
const hashOf = (salt: string, pin: string) => Crypto.digestStringAsync(Crypto.CryptoDigestAlgorithm.SHA256, `${salt}:${pin}`)

/** Remembers a PIN that the server has just accepted. */
export async function pinCheck(pin: string, offlineDays: number): Promise<PinCheck> {
  const salt = hex(Crypto.getRandomBytes(16))
  return { salt, hash: await hashOf(salt, pin), acceptedAt: Date.now(), offlineDays, failures: 0 }
}

export async function matchesPin({ salt, hash }: PinCheck, pin: string): Promise<boolean> {
  return (await hashOf(salt, pin)) === hash
}

/** Whether the phone may look at a PIN at all, or the driver needs a connection. */
export function acceptsOffline({ acceptedAt, offlineDays, failures }: PinCheck): boolean {
  const age = Date.now() - acceptedAt
  return offlineDays > 0 && failures < maxFailures && age >= -clockSlackMs && age <= offlineDays * dayMs
}
