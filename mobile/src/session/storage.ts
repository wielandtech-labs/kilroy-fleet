// SPDX-License-Identifier: Apache-2.0
import { File, Paths } from 'expo-file-system'
import * as SecureStore from 'expo-secure-store'

type Name = 'server' | 'account'

const options: SecureStore.SecureStoreOptions = {
  // Never in a backup, but readable while the phone is locked, so that sending can go on.
  keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY,
}

let lastWrite: Promise<unknown> = Promise.resolve()

/** Keeps a value in the phone's keychain or keystore; null removes it. Writes happen in order. */
export function store(name: Name, value: object | null): Promise<void> {
  const write = lastWrite.then(() =>
    value === null
      ? SecureStore.deleteItemAsync(name, options)
      : SecureStore.setItemAsync(name, JSON.stringify(value), options),
  )
  lastWrite = write.catch(() => {})
  return write
}

/**
 * An iPhone keeps the values when the app is deleted, so a new installation would open as the
 * previous driver. A file is deleted with the app, so its absence means that this is the first start.
 */
export async function forgetEarlierInstallation(): Promise<void> {
  const marker = new File(Paths.document, 'installed')
  if (marker.exists) return
  await store('account', null)
  await store('server', null)
  marker.create()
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
