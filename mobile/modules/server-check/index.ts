// SPDX-License-Identifier: Apache-2.0
import { requireNativeModule } from 'expo'

export type ConnectionFailure = 'not_found' | 'unreachable' | 'certificate_expired' | 'certificate_invalid'

interface ServerCheck {
  failureOf(url: string): Promise<ConnectionFailure | null>
}

/**
 * Connects to a server, and says why that failed, or null if it worked. Only the phone's own
 * code can tell an expired certificate from other failures, in every language and version.
 */
export function failureOf(url: string): Promise<ConnectionFailure | null> {
  return requireNativeModule<ServerCheck>('ServerCheck').failureOf(url)
}
