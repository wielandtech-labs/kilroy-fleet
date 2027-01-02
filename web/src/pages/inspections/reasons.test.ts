// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test } from 'vitest'
import contracts from '../../../../docs/CONTRACTS.md?raw'
import rules from '../../../../server/internal/verdict/verdict.go?raw'
import { NoPhotoReason, NoScanReason } from '../../api/client.gen.ts'
import en from '../../text/en.json'
import { flagText, noPhotoText, reasonText } from './reasons.ts'

/** The text between two markers. Fails if one is gone, so that the test cannot pass on nothing. */
function between(text: string, start: string, end: string): string {
  const from = text.indexOf(start)
  const to = text.indexOf(end, from + start.length)
  expect(from, start).toBeGreaterThanOrEqual(0)
  expect(to, end).toBeGreaterThan(from)
  return text.slice(from, to)
}

const codesIn = (text: string, pattern: RegExp) => [...text.matchAll(pattern)].map(([, code]) => code)
const explained = (texts: object) => Object.keys(texts).filter((code) => code !== 'unknown').sort()

test('every reason code in the contract and in the server has a sentence', () => {
  const table = between(contracts, '## Verdict rules', 'Flags are added')
  const inContract = table.split('\n').filter((line) => /^\| \d/.test(line)).flatMap((line) => codesIn(line.split('|').at(-2)!, /`(\w+)`/g))
  const inServer = [...codesIn(between(rules, '// Reason codes.', ')'), /= "(\w+)"/g), ...Object.values(NoScanReason)]
  expect(explained(en.scan_reason)).toEqual(inContract.sort())
  expect(explained(en.scan_reason)).toEqual(inServer.sort())
  for (const code of inContract) expect(reasonText(code), code).toMatch(/^[A-Z][^_{}]+\.$/)
})

test('every reason for a missing photo has a sentence', () => {
  expect(explained(en.no_photo_reason)).toEqual(Object.values(NoPhotoReason).sort())
  for (const code of Object.values(NoPhotoReason)) expect(noPhotoText(code), code).toMatch(/^There is no photo\. [^_{}]+\.$/)
  expect(noPhotoText('new_code')).toContain('new_code')
})

test('every flag in the contract and in the server has a sentence', () => {
  const inContract = codesIn(between(contracts, 'Flags are added', 'Counter gaps'), /^- `(\w+)`/gm)
  const inServer = codesIn(between(rules, '// Flags.', ')'), /= "(\w+)"/g)
  expect(explained(en.scan_flag)).toEqual(inContract.sort())
  expect(explained(en.scan_flag)).toEqual(inServer.sort())
})

test('a flag says what to check, and accuses nobody', () => {
  for (const code of [...explained(en.scan_flag), 'from_a_newer_server']) expect(flagText(code), code).toMatch(/^Check /)
  const texts = JSON.stringify([en.scan_flag, en.scan_reason, en.scan_text, en.level_text])
  expect(texts).not.toMatch(/fake|forg|cheat|fraud|tamper|lied|lying|dishonest|suspicious|violat|manipulat|falsif|pretend/i)
})

test('a code that is newer than the page is shown as it is', () => {
  expect(reasonText('new_code')).toContain('new_code')
  expect(flagText('toString')).toContain('toString')
})
