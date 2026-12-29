// SPDX-License-Identifier: Apache-2.0
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { palettes, touchHeight, type Colors } from './theme'

function luminance(color: string): number {
  const [r, g, b] = [1, 3, 5]
    .map((start) => parseInt(color.slice(start, start + 2), 16) / 255)
    .map((value) => (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrast(one: string, other: string): number {
  const [dark, light] = [luminance(one), luminance(other)].toSorted((a, b) => a - b)
  return (light + 0.05) / (dark + 0.05)
}

describe.each(Object.entries(palettes))('in %s mode', (_, colors) => {
  test.each<[keyof Colors, keyof Colors]>([
    ['text', 'background'],
    ['text', 'noticeBackground'],
    ['text', 'problemBackground'],
    ['quiet', 'background'],
    ['action', 'background'],
    ['onAction', 'action'],
    ['problem', 'background'],
    ['problem', 'problemBackground'],
    ['background', 'problem'],
    ['success', 'successBackground'],
    ['onDanger', 'danger'],
  ])('%s can be read on %s', (text, background) => {
    expect(contrast(colors[text], colors[background])).toBeGreaterThanOrEqual(7)
  })

  test('borders can be seen', () => {
    expect(contrast(colors.border, colors.background)).toBeGreaterThanOrEqual(3)
  })
})

test('targets are large, and nothing keeps text from growing', () => {
  expect(touchHeight).toBeGreaterThanOrEqual(48)
  const files = readdirSync('src', { recursive: true, encoding: 'utf8' }).filter((name) => /(?<!\.test)\.tsx$/.test(name))
  expect(files.length).toBeGreaterThan(10)
  for (const file of files) {
    const code = readFileSync(join('src', file), 'utf8')
    expect([file, code.match(/allowFontScaling|maxFontSizeMultiplier|numberOfLines|\bmaxHeight:/)]).toEqual([file, null])
    // A fixed height would cut off large text. The dot of the connection has no text.
    if (!file.endsWith('SyncStatus.tsx')) expect([file, code.match(/[^a-zA-Z]height: \d/)]).toEqual([file, null])
  }
})
