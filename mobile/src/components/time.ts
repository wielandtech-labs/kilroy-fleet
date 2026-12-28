// SPDX-License-Identifier: Apache-2.0

/** A date and time in the form that the phone uses. */
export const localTime = (time: string | Date) =>
  new Date(time).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
