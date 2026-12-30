// SPDX-License-Identifier: AGPL-3.0-or-later
import type { RemovalCounts } from '../../api/client.gen.ts'
import { t } from '../../text/index.ts'

const kinds = ['inspections', 'defects', 'report_reviews', 'expected_inspections', 'photos'] as const

export function isNone(counts: RemovalCounts): boolean {
  return kinds.every((kind) => counts[kind] === 0)
}

/** How many records of each kind are removed. */
export default function Counts({ counts }: { counts: RemovalCounts }) {
  return (
    <dl className="counts">
      {kinds.map((kind) => (
        <div key={kind}><dt>{t(`retention.${kind}`)}</dt><dd>{counts[kind].toLocaleString('en')}</dd></div>
      ))}
    </dl>
  )
}
