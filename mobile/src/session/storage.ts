// SPDX-License-Identifier: Apache-2.0
import { File, Paths } from 'expo-file-system'
import * as SecureStore from 'expo-secure-store'

/** Where the account of a driver who signed in with a PIN is. The keychain takes only small values, so each has its own. */
export type DriverName = `driver.${string}`
/** `phone` lists the drivers, and `pending` is a sign-in with a work account that has begun in the browser. */
type Name = 'server' | 'account' | 'phone' | 'pending' | DriverName

const options: SecureStore.SecureStoreOptions = {
  // Never in a backup, but readable while the phone is locked, so that sending can go on.
  keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY,
}

let lastWrite: Promise<unknown> = Promise.resolve()

function inOrder<T>(write: () => Promise<T>): Promise<T> {
  const result = lastWrite.then(write)
  lastWrite = result.catch(() => {})
  return result
}

/** Keeps a value in the phone's keychain or keystore; null removes it. Writes happen in order. */
export function store(name: Name, value: object | null): Promise<void> {
  return inOrder(async () => {
    if (value === null) return SecureStore.deleteItemAsync(name, options)
    await claimInstallation()
    await SecureStore.setItemAsync(name, JSON.stringify(value), options)
  })
}

/** The earlier values are gone, but the file that says so could not be written yet. */
let unmarked = false

/**
 * An iPhone keeps the values when the app is deleted, so a new installation would open as the
 * previous driver. A file is deleted with the app, so its absence means that this is the first start.
 */
async function claimInstallation(): Promise<void> {
  const marker = new File(Paths.document, 'installed')
  if (marker.exists) return
  if (!unmarked) {
    const drivers = (await load<{ drivers: DriverName[] }>('phone'))?.drivers ?? []
    for (const name of [...drivers, 'phone', 'pending', 'account', 'server']) await SecureStore.deleteItemAsync(name, options)
    unmarked = true
  }
  try {
    marker.create()
  } catch {
    // The next write tries again.
  }
  // An iPhone can fail to create the file without an error.
  unmarked = !marker.exists
}

/** Returns false if values of an earlier installation may still be there. Do not load them then. */
export function forgetEarlierInstallation(): Promise<boolean> {
  return inOrder(claimInstallation).then(
    () => true,
    () => false,
  )
}

/** Returns null if there is no value, or if the phone can no longer decrypt it. */
export async function load<T>(name: Name): Promise<T | null> {
  try {
    const value = await SecureStore.getItemAsync(name, options)
    return value === null ? null : (JSON.parse(value) as T)
  } catch {
    return null
  }
}
