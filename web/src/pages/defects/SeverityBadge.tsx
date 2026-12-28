// SPDX-License-Identifier: AGPL-3.0-or-later
import type { DefectSeverity } from '../../api/client.gen.ts'
import { t } from '../../text/index.ts'

export default function SeverityBadge({ value }: { value: DefectSeverity }) {
  return <span className={`badge ${value === 'safety' ? 'danger' : 'neutral'}`}>{t(`severity.${value}`)}</span>
}
