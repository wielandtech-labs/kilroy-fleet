// SPDX-License-Identifier: AGPL-3.0-or-later

/** The columns of a vehicle file, in the order that the server exports them. */
export const columns = ['unit_number', 'type', 'site', 'vin', 'serial_number', 'plate', 'meter_unit'] as const

/** A row of a file. Its number is the one that the server uses: the line on which it starts. */
export interface CsvRow {
  number: number
  cells: string[]
}

/**
 * Splits a CSV file into rows, to show them beside what the server says about them. The server
 * decides what is valid, so this accepts anything, and skips empty lines as the server does.
 */
export function readCsv(text: string): CsvRow[] {
  const rows: CsvRow[] = []
  let line = 1
  let row: CsvRow = { number: line, cells: [] }
  let cell = ''
  let isQuoted = false
  const endRow = () => {
    if (row.cells.length > 0 || cell !== '') rows.push({ ...row, cells: [...row.cells, cell] })
    cell = ''
    row = { number: line, cells: [] }
  }
  const content = text.replace(/^\ufeff/, '').replaceAll('\r\n', '\n')
  for (let i = 0; i < content.length; i++) {
    const char = content[i]
    if (char === '\n') line++
    if (isQuoted) {
      if (char !== '"') cell += char
      else if (content[i + 1] === '"') cell += content[++i]
      else isQuoted = false
    } else if (char === '"' && cell === '') isQuoted = true
    else if (char === ',') {
      row.cells.push(cell)
      cell = ''
    } else if (char === '\n') endRow()
    else cell += char
  }
  endRow()
  return rows
}
