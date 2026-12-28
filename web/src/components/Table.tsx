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
    retry: (): void => void query.refetch(),
    page: cursors.length + 1,
    next: next ? () => setPlace({ id, cursors: [...cursors, next] }) : undefined,
    previous: cursors.length > 0 ? () => setPlace({ id, cursors: cursors.slice(0, -1) }) : undefined,
  }
}

type List<T> = ReturnType<typeof useList<T>>

/** What useQuery returns for a whole list, or something put together from several. */
export interface Whole<T> {
  data?: T[]
  error: Error | null
  refetch: () => unknown
}

const rowsOnPage = 50

/**
 * Pages through a list that is already in the browser, showing the rows that match. The
 * filters are what `matches` depends on; a change of them goes back to the first page.
 */
export function useLocalList<T>(whole: Whole<T>, filters: Record<string, string>, matches: (row: T) => boolean): List<T> {
  const id = JSON.stringify(filters)
  const [place, setPlace] = useState({ id, page: 1 })
  const found = whole.data?.filter(matches)
  const last = Math.max(1, Math.ceil((found?.length ?? 0) / rowsOnPage))
  const page = place.id === id ? Math.min(place.page, last) : 1
  return {
    rows: found?.slice((page - 1) * rowsOnPage, page * rowsOnPage),
    error: whole.error,
    busy: false,
    retry: () => void whole.refetch(),
    page,
    next: page < last ? () => setPlace({ id, page: page + 1 }) : undefined,
    previous: page > 1 ? () => setPlace({ id, page: page - 1 }) : undefined,
  }
}

export interface Column<T> {
  header: string
  cell: (row: T) => ReactNode
  /** Aligns numbers so that they can be compared. */
  numeric?: boolean
}

interface PagesProps<T> {
  list: List<T>
  /** Shown in place of the rows when there are none. */
  empty?: ReactNode
  /** Shows the rows of one page. */
  children: (rows: T[]) => ReactNode
}

/** What is around the rows of a list: buttons to change the page, and what to show without rows. */
export function Pages<T>({ list, empty, children }: PagesProps<T>) {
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
      {list.rows.length > 0 ? children(list.rows) : empty || <EmptyState title={t('table.empty')}>{t('table.empty_text')}</EmptyState>}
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

interface Props<T extends { id: string }> {
  /** Says what the table holds, for screen readers. */
  caption: string
  /** The first column names the row. */
  columns: Column<T>[]
  list: List<T>
  /** Shown in place of the table when there are no rows. */
  empty?: ReactNode
}

export function Table<T extends { id: string }>({ caption, columns, list, empty }: Props<T>) {
  return (
    <Pages list={list} empty={empty}>
      {(rows) => (
        // Wide tables scroll sideways on phones, which must also work by keyboard.
        // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        <section className="table" aria-label={caption} tabIndex={0} aria-busy={list.busy}>
          <table>
            <caption className="hidden">{caption}</caption>
            <thead>
              <tr>{columns.map((c) => <th key={c.header} scope="col" className={c.numeric ? 'numeric' : undefined}>{c.header}</th>)}</tr>
            </thead>
            <tbody>
              {rows.map((row) => (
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
    </Pages>
  )
}
