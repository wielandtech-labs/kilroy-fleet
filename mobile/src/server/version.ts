// SPDX-License-Identifier: Apache-2.0

function numbers(version: string): number[] | undefined {
  return /^\d+(\.\d+)*/.exec(version)?.[0].split('.').map(Number)
}

/** Whether `version` comes before `minimum`. A version that cannot be read never does. */
export function isOlder(version: string, minimum: string): boolean {
  const have = numbers(version)
  const need = numbers(minimum)
  if (have === undefined || need === undefined) return false
  for (let i = 0; i < Math.max(have.length, need.length); i++) {
    const difference = (have[i] ?? 0) - (need[i] ?? 0)
    if (difference !== 0) return difference < 0
  }
  return false
}
