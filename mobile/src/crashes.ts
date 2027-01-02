// SPDX-License-Identifier: Apache-2.0
import { Directory, File, Paths } from 'expo-file-system'
import type { NewCrashReport } from '../api/client.gen'
import { appVersion, platform } from './session/session'
import { newId } from './walkaround/ids'

/** A crash as it waits on the phone. */
export interface SavedCrash {
  /** The server that the phone was connected to, or null if that was not known yet. */
  server: string | null
  report: Pick<NewCrashReport, 'source' | 'version' | 'platform' | 'screen' | 'message' | 'stack' | 'happened_at'>
}

/** More would not tell an admin more, and could fill the phone. */
const maxSaved = 20
const maxMessage = 1000
const maxStack = 20_000

/** The phone never puts this folder in a backup. It can delete it when it runs out of space. */
const folder = () => new Directory(Paths.cache, 'crashes')

let server: string | null = null
let screen: string | undefined
let listener: (() => void) | undefined
/** What was saved since the app was opened. A screen can fail each time it is drawn. */
const seen = new Set<string>()

/** Says where the app is, for a crash that comes later. */
export function setCrashPlace(place: { server?: string | null; screen?: string }): void {
  if (place.server !== undefined) server = place.server
  if (place.screen !== undefined) screen = place.screen
}

/** Calls back after each crash that the app survived. */
export function onCrash(callback: () => void): () => void {
  listener = callback
  return () => {
    if (listener === callback) listener = undefined
  }
}

/** Saves a crash at once, without waiting for anything: the app may be gone a moment later. Never fails. */
export function saveCrash(error: unknown): void {
  try {
    const { message, stack } = describe(error)
    if (seen.has(message + stack)) return
    seen.add(message + stack)
    folder().create({ intermediates: true, idempotent: true })
    if (folder().list().length >= maxSaved) return
    const crash: SavedCrash = {
      server,
      report: { source: 'app', version: appVersion, platform, screen, message, stack, happened_at: new Date().toISOString() },
    }
    new File(folder(), `${newId()}.json`).writeSync(JSON.stringify(crash))
  } catch {
    // There is nobody left to tell.
  }
  listener?.()
}

function describe(error: unknown): { message: string; stack: string } {
  if (!(error instanceof Error)) return { message: String(error).slice(0, maxMessage), stack: '' }
  return { message: `${error.name}: ${error.message}`.slice(0, maxMessage), stack: (error.stack ?? '').slice(0, maxStack) }
}

/** The crashes that are still on the phone, by their ID. One that cannot be read is deleted. */
export function savedCrashes(): Map<string, SavedCrash> {
  const found = new Map<string, SavedCrash>()
  try {
    if (!folder().exists) return found
    for (const file of folder().list()) {
      if (!(file instanceof File)) continue
      try {
        found.set(file.name.replace('.json', ''), JSON.parse(file.textSync()) as SavedCrash)
      } catch {
        file.delete()
      }
    }
  } catch {
    // The next time may work.
  }
  return found
}

export function deleteCrash(id: string): void {
  const file = new File(folder(), `${id}.json`)
  if (file.exists) file.delete()
}

/** Saves every error that nothing in the app catches. In a released app, such an error closes it. */
export function watchForCrashes(): void {
  const next = ErrorUtils.getGlobalHandler()
  ErrorUtils.setGlobalHandler((error, isFatal) => {
    saveCrash(error)
    next(error, isFatal)
  })
}
