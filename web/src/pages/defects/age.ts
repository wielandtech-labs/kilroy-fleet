// SPDX-License-Identifier: AGPL-3.0-or-later

const day = 24 * 60 * 60_000 // milliseconds

/** How long ago a defect was reported, in days: at least the first number, and less than the second. */
const ranges = { day: [0, 1], week: [1, 7], month: [7, 30], older: [30, Infinity] } as const
type Age = keyof typeof ranges

export const ages = Object.keys(ranges) as Age[]

/** The times between which a defect of this age was reported. Every defect has exactly one age. */
export function reportedWithin(age: string, now = Date.now()): { from?: string; to?: string } {
  if (!ages.includes(age as Age)) return {}
  const [least, most] = ranges[age as Age]
  const before = (days: number) => new Date(now - days * day).toISOString()
  return {
    from: most === Infinity ? undefined : before(most),
    to: least === 0 ? undefined : before(least), // a phone's clock can be ahead
  }
}
