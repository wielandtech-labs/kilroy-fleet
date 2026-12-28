// SPDX-License-Identifier: Apache-2.0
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

/** Returns null if there is no value, or if the phone can no longer decrypt it. */
export async function load<T>(name: Name): Promise<T | null> {
  try {
    const value = await SecureStore.getItemAsync(name, options)
    return value === null ? null : (JSON.parse(value) as T)
  } catch {
    return null
  }
}
