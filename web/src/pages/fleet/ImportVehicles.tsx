// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useNavigate } from 'react-router'
import { importVehicles, type VehicleImportIssue, type VehicleImportProblem } from '../../api/client.gen.ts'
import { ApiError, call, errorText, hasCode } from '../../api/errors.ts'
import { TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { vehiclesKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import { columns, readCsv } from './csv.ts'

/** Shows what a file would do, row by row, before saving it. */
export default function ImportVehicles() {
  const navigate = useNavigate()
  const notify = useNotify()
  // Each check returns the text it read, because an earlier file can be read later than the one that is shown.
  const check = useMutation({
    mutationFn: async (file: File) => {
      const text = await readText(file)
      try {
        return { text, preview: await call(importVehicles(text, { dry_run: true })) }
      } catch (error) {
        const mistakes = mistakesIn(error)
        if (!mistakes) throw error
        return { text, mistakes }
      }
    },
  })
  const save = useSave({
    save: (text: string) => call(importVehicles(text)),
    refresh: vehiclesKey,
    onSaved: ({ created, updated }) => notify({ tone: 'success', text: t('import.done', { created, updated }) }),
  })

  // The fleet can change after the check, so saving can find mistakes too.
  const mistakes = mistakesIn(save.error) ?? check.data?.mistakes
  const error = mistakes ? undefined : save.error ?? check.error
  const preview = mistakes ? undefined : check.data?.preview
  const issues = mistakes ?? preview?.warnings
  return (
    <Page title={t('import.title')}>
      <div className="import">
        <p>{t('import.intro', { columns: columns.join(', ') })}</p>
        <p>{t('import.updates')}</p>
        <TextField
          label={t('import.file')} type="file" accept=".csv,text/csv"
          onClick={(event) => { event.currentTarget.value = '' }} // so that a corrected file with the same name counts as a change
          onChange={(event) => {
            const file = event.target.files?.[0]
            if (!file || save.isPending) return
            save.reset()
            check.mutate(file)
          }}
        />
        {check.isPending && <output>{t('import.checking')}</output>}
        {mistakes && <p className="form-error" role="alert">{t('import.rejected', { count: mistakes.length })}</p>}
        {error && <p className="form-error" role="alert">{error instanceof FileError ? error.message : errorText(error)}</p>}
        {check.data && preview && (
          <>
            <output>
              <p>{t('import.ready')}</p>
              <ul>
                <li>{t('import.added', { count: preview.created })}</li>
                <li>{t('import.updated', { count: preview.updated })}</li>
                <li>{t('import.unchanged', { count: preview.unchanged })}</li>
              </ul>
              {preview.warnings.length > 0 && <p>{t('import.warnings', { count: preview.warnings.length })}</p>}
            </output>
            <div className="buttons">
              <button
                type="button" className="primary" aria-disabled={save.isPending}
                onClick={() => { if (!save.isPending) save.mutate(check.data.text, { onSuccess: () => navigate('/vehicles') }) }}
              >
                {t('import.submit')}
              </button>
            </div>
          </>
        )}
      </div>
      {check.data && issues && <Rows key={check.submittedAt} text={check.data.text} issues={issues} />}
    </Page>
  )
}

/** What the server found wrong in the file, if that is why it refused it. */
function mistakesIn(error: unknown): VehicleImportIssue[] | undefined {
  return hasCode(error, 'import_rejected') ? ((error as ApiError).problem as VehicleImportProblem).errors : undefined
}

/** The rows of the file, those with something wrong first. */
function Rows({ text, issues }: { text: string; issues: VehicleImportIssue[] }) {
  const rows = useMemo(() => {
    const [headers, ...lines] = readCsv(text)
    const places = columns.map((column) => headers?.cells.findIndex((header) => header.trim().toLowerCase() === column) ?? -1)
    const found = new Map([headers, ...lines].filter(Boolean).map(({ number, cells }) => [
      number, { id: String(number), number, cells: places.map((place) => cells[place]), issues: [] as VehicleImportIssue[] },
    ]))
    for (const issue of issues) {
      // An empty file has no row to show the mistake beside.
      if (!found.has(issue.row)) found.set(issue.row, { id: String(issue.row), number: issue.row, cells: [], issues: [] })
      found.get(issue.row)!.issues.push(issue)
    }
    if (headers && found.get(headers.number)!.issues.length === 0) found.delete(headers.number)
    return [...found.values()].sort((a, b) => Number(b.issues.length > 0) - Number(a.issues.length > 0) || a.number - b.number)
  }, [text, issues])
  const list = useLocalList({ data: rows, error: null, refetch: () => {} }, {}, () => true)
  return (
    <section>
      <h2>{t('import.rows')}</h2>
      <Table
        caption={t('import.rows')} list={list}
        columns={[
          { header: t('import.row'), cell: (row) => row.number },
          ...(issues.length > 0 ? [{
            header: t('import.problems'),
            cell: (row: (typeof rows)[number]) => row.issues.length > 0 && (
              <ul className="problem">
                {row.issues.map(({ column, message }) => (
                  <li key={column + message}>{column ? t('import.problem', { column, message }) : message}</li>
                ))}
              </ul>
            ),
          }] : []),
          ...columns.map((column, i) => ({ header: column, cell: (row: (typeof rows)[number]) => row.cells[i] })),
        ]}
      />
    </section>
  )
}

/** A file that cannot be sent. Its message is for the user. */
class FileError extends Error {}

/** Reads a file as UTF-8. The browser would otherwise replace what it cannot read, and the server could not tell. */
async function readText(file: File): Promise<string> {
  let bytes: ArrayBuffer
  try {
    bytes = await file.arrayBuffer()
  } catch {
    throw new FileError(t('import.unreadable'))
  }
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    throw new FileError(t('import.not_utf8'))
  }
}
