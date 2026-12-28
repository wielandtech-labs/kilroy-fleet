// SPDX-License-Identifier: AGPL-3.0-or-later
const format = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' })

/** Shows a time from the server in the time zone of the browser. */
export function dateTime(time: string): string {
  return format.format(new Date(time))
}
