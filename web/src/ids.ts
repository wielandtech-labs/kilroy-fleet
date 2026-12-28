// SPDX-License-Identifier: AGPL-3.0-or-later

/** Makes a UUIDv7, for the records whose ID the sender chooses. */
export function newId(): string {
  const time = Date.now().toString(16).padStart(12, '0')
  return `${time.slice(0, 8)}-${time.slice(8)}-7${crypto.randomUUID().slice(15)}`
}
