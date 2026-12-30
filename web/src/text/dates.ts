// SPDX-License-Identifier: AGPL-3.0-or-later
const format = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' })

const dayFormat = new Intl.DateTimeFormat('en', { dateStyle: 'full', timeZone: 'UTC' })

/** Shows a calendar day, such as 2026-12-28, which is the same in every time zone. */
export function calendarDay(day: string): string {
  return dayFormat.format(new Date(`${day}T00:00:00Z`))
}

const shortDayFormat = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeZone: 'UTC' })

/** Shows a calendar day in short, such as Dec 28, 2026. */
export function shortDay(day: string): string {
  return shortDayFormat.format(new Date(`${day}T00:00:00Z`))
}

/** Shows a time from the server in the time zone of the browser. */
export function dateTime(time: string): string {
  return format.format(new Date(time))
}

/**
 * Shows a time in the time zone of a site, and names the zone. Everyone who opens a link to a
 * record then reads the same time, wherever they are.
 */
export function siteTime(time: string, timeZone: string, { seconds = false } = {}): string {
  const options: Intl.DateTimeFormatOptions = {
    year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: seconds ? '2-digit' : undefined, timeZoneName: 'short',
  }
  try {
    return new Intl.DateTimeFormat('en-US', { ...options, timeZone }).format(new Date(time))
  } catch { // an old browser may not know the zone
    return new Intl.DateTimeFormat('en-US', { ...options, timeZone: 'UTC' }).format(new Date(time))
  }
}
