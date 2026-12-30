// SPDX-License-Identifier: AGPL-3.0-or-later
import type { DefectStatus, ExpectedStatus, ExportStatus, InspectionResult, ScanVerdict, TagStatus, VehicleStatus, WebhookDeliveryStatus } from '../api/client.gen.ts'
import { t } from '../text/index.ts'

type Tone = 'neutral' | 'info' | 'good' | 'warning' | 'danger'

interface Values {
  vehicle: VehicleStatus
  defect: DefectStatus
  expected: ExpectedStatus
  scan: ScanVerdict
  result: InspectionResult
  tag: TagStatus
  delivery: WebhookDeliveryStatus
  export: ExportStatus
}
type Kind = keyof Values

const tones: { [K in Kind]: Record<Values[K], Tone> } = {
  // Never green: the product does not say that a vehicle is safe.
  vehicle: { ok: 'neutral', open_defects: 'warning', do_not_operate: 'danger' },
  defect: { open: 'warning', in_progress: 'info', waiting_parts: 'info', resolved: 'good', closed: 'neutral' },
  expected: { due: 'info', done: 'good', late: 'warning', missed: 'danger', excused: 'neutral' },
  scan: { pending: 'neutral', strong: 'good', basic: 'info', unverified: 'warning', rejected: 'danger' },
  // Not green either, because it only repeats what the driver reported.
  result: { no_defects: 'neutral', defects: 'warning', missed: 'danger' },
  tag: { unassigned: 'neutral', active: 'good', damaged: 'warning', retired: 'neutral' },
  delivery: { pending: 'info', delivered: 'good', failed: 'danger' },
  export: { pending: 'info', ready: 'good', failed: 'danger' },
}

type Props = { [K in Kind]: { kind: K; value: Values[K] } }[Kind]

/** Shows a status in words. The color only repeats it. */
export default function StatusBadge({ kind, value }: Props) {
  const tone = (tones[kind] as Record<string, Tone>)[value]
  return <span className={`badge ${tone}`}>{t(`status.${kind}.${value}` as 'status.vehicle.ok')}</span>
}
