// SPDX-License-Identifier: AGPL-3.0-or-later
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { errorText } from '../api/errors.ts'
import type { NextCursor } from '../api/client.gen.ts'
import { t } from '../text/index.ts'
import EmptyState from './EmptyState.tsx'

interface Page<T> {
  items: T[]
  next_cursor: NextCursor
}

/**
 * Reads a list from the server one page at a time. The key names the list and holds its
 * filters, such as ['users', filters]; a change of filters goes back to the first page.
 */
export function useList<T>(key: readonly unknown[], load: (cursor?: string) => Promise<Page<T>>) {
  const id = JSON.stringify(key)
  // The cursors of the pages after the first, up to the one shown.
  const [place, setPlace] = useState<{ id: string; cursors: string[] }>({ id, cursors: [] })
  const cursors = place.id === id ? place.cursors : []
  const cursor = cursors.at(-1)
  const query = useQuery({
    queryKey: [...key, { cursor }],
    queryFn: () => load(cursor),
    placeholderData: keepPreviousData,
  })
  const next = query.isPlaceholderData ? null : query.data?.next_cursor
  return {
    rows: query.data?.items,
    error: query.error,
    busy: query.isPlaceholderData,
    retry: () => void query.refetch(),
    page: cursors.length + 1,
    next: next ? () => setPlace({ id, cursors: [...cursors, next] }) : undefined,
    previous: cursors.length > 0 ? () => setPlace({ id, cursors: cursors.slice(0, -1) }) : undefined,
  }
}

export interface Column<T> {
  header: string
  cell: (row: T) => ReactNode
  /** Aligns numbers so that they can be compared. */
  numeric?: boolean
}

interface Props<T extends { id: string }> {
  /** Says what the table holds, for screen readers. */
  caption: string
  /** The first column names the row. */
  columns: Column<T>[]
  list: ReturnType<typeof useList<T>>
  /** Shown in place of the table when there are no rows. */
  empty?: ReactNode
}

export function Table<T extends { id: string }>({ caption, columns, list, empty }: Props<T>) {
  if (!list.rows) {
    if (!list.error) return <output>{t('loading')}</output>
    return (
      <div className="empty">
        <p role="alert">{errorText(list.error)}</p>
        <button type="button" onClick={list.retry}>{t('try_again')}</button>
      </div>
    )
  }
  const isPaged = list.page > 1 || list.next !== undefined
  return (
    <>
      {list.rows.length === 0 ? (
        empty ?? <EmptyState title={t('table.empty')}>{t('table.empty_text')}</EmptyState>
      ) : (
        // Wide tables scroll sideways on phones, which must also work by keyboard.
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        <section className="table" aria-label={caption} tabIndex={0} aria-busy={list.busy}>
          <table>
            <caption className="hidden">{caption}</caption>
            <thead>
              <tr>{columns.map((c) => <th key={c.header} scope="col" className={c.numeric ? 'numeric' : undefined}>{c.header}</th>)}</tr>
            </thead>
            <tbody>
              {list.rows.map((row) => (
                <tr key={row.id}>
                  {columns.map((c, i) => i === 0
                    ? <th key={c.header} scope="row">{c.cell(row)}</th>
                    : <td key={c.header} className={c.numeric ? 'numeric' : undefined}>{c.cell(row)}</td>)}
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
      {isPaged && (
        <nav className="pager" aria-label={t('table.pages')}>
          {/* Not disabled at either end, because that would drop the keyboard's place. */}
          <button type="button" aria-disabled={!list.previous} onClick={list.previous}>{t('table.previous')}</button>
          <output>{t('table.page', { number: list.page })}</output>
          <button type="button" aria-disabled={!list.next} onClick={list.next}>{t('table.next')}</button>
        </nav>
      )}
    </>
  )
}
