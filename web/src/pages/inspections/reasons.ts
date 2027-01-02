// SPDX-License-Identifier: AGPL-3.0-or-later

// Puts the codes of the verdict rules into plain words. The server can send a code that is newer
// than this page, which may have been open for days.
import en from '../../text/en.json'
import { t } from '../../text/index.ts'

export const noPhotoText = (code: string) => explain('no_photo_reason', code)

export const reasonText = (code: string) => explain('scan_reason', code)

/** Says what to check. A flag is a hint for a review, and never says that someone did wrong. */
export const flagText = (code: string) => explain('scan_flag', code)

function explain(kind: 'scan_reason' | 'scan_flag' | 'no_photo_reason', code: string): string {
  return Object.hasOwn(en[kind], code) ? t(`${kind}.${code}` as 'scan_reason.other') : t(`${kind}.unknown`, { code })
}
