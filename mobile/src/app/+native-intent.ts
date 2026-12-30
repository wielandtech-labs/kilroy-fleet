// SPDX-License-Identifier: Apache-2.0
import { receive } from '../session/workAccount'

/** Expo Router asks here about every address that opens the app. The answer of a sign-in is not a screen. */
export function redirectSystemPath({ path, initial }: { path: string; initial: boolean }): string {
  if (!receive(path)) return path
  return initial ? '/' : '' // an empty path leaves the open screen as it is
}
