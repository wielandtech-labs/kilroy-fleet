// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test } from 'vitest'
import { readCsv } from './csv.ts'

test.each([
  ['plain rows', 'a,b\n1,2\n', [[1, 'a', 'b'], [2, '1', '2']]],
  ['a byte order mark and Windows line ends', '\ufeffa,b\r\n1,2\r\n', [[1, 'a', 'b'], [2, '1', '2']]],
  ['empty lines, which still count', 'a\n\n\n1', [[1, 'a'], [4, '1']]],
  ['commas and quotation marks in quotes', '"a,b","say ""hi"""', [[1, 'a,b', 'say "hi"']]],
  ['a line break in quotes', 'a\n"1\n2",3\n4', [[1, 'a'], [2, '1\n2', '3'], [4, '4']]],
  ['empty cells', ',\n,x,', [[1, '', ''], [2, '', 'x', '']]],
  ['a quotation mark that never closes', 'a\n"1,2\n3', [[1, 'a'], [2, '1,2\n3']]],
  ['nothing', '', []],
])('reads %s', (_, text, rows) => {
  expect(readCsv(text).map(({ number, cells }) => [number, ...cells])).toEqual(rows)
})
