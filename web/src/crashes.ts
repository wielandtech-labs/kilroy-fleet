// SPDX-License-Identifier: AGPL-3.0-or-later
import type { QueryClient } from '@tanstack/react-query'
import { reportCrash as send } from './api/client.gen.ts'
import { newId } from './ids.ts'
import { metaQuery } from './session.ts'

/** What was reported since the page was loaded. The same error can come back each time something is drawn. */
const reported = new Set<string>()

/** Tells the server about a bug that broke a screen. Never fails: the user can do nothing about it. */
export async function reportCrash(error: unknown, client: QueryClient): Promise<void> {
  const happenedAt = new Date().toISOString()
  const screen = window.location.pathname // the rest of an address can hold a secret or what someone searched for
  const { message, stack } = error instanceof Error
    ? { message: `${error.name}: ${error.message}`, stack: error.stack ?? '' }
    : { message: String(error), stack: '' }
  if (reported.has(message + stack)) return
  reported.add(message + stack)
  try {
    const { server_version: version } = await client.ensureQueryData(metaQuery)
    await send(newId(), {
      source: 'dashboard', version, platform: navigator.userAgent, screen, message: message.slice(0, 1000), stack: stack.slice(0, 20_000),
      happened_at: happenedAt, phone_time_at_sync: new Date().toISOString(),
    })
  } catch {
    // There is no connection, or nobody is signed in.
  }
}

/** Reports errors that leave the screen as it is, such as from a button, until the returned function is called. */
export function watchForCrashes(client: QueryClient): () => void {
  const listen = ({ error }: ErrorEvent) => {
    if (error) void reportCrash(error, client) // browsers also warn this way, without an error
  }
  window.addEventListener('error', listen)
  return () => window.removeEventListener('error', listen)
}
