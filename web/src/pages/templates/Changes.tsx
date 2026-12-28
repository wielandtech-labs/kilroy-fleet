// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../../text/index.ts'
import type { Change } from './compare.ts'

/** Shows what is different from the previous version. */
export default function Changes({ changes }: { changes: Change[] }) {
  if (changes.length === 0) return <p>{t('changes.same')}</p>
  return (
    <ul className="changes">
      {changes.map(({ text, before, after }, i) => (
        // oxlint-disable-next-line react/no-array-index-key
        <li key={i}>
          <p>{text}</p>
          {before && <p className="hint"><strong>{t('changes.before')}</strong> {before}</p>}
          {after && <p className="hint"><strong>{t('changes.after')}</strong> {after}</p>}
        </li>
      ))}
    </ul>
  )
}
