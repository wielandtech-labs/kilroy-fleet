// SPDX-License-Identifier: AGPL-3.0-or-later
import { DefectEventKind, DefectStatus, type DefectEvent, type DefectWork } from '../../api/client.gen.ts'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import Photos from '../inspections/Photos.tsx'
import { noPhotoText } from '../inspections/reasons.ts'

interface Props {
  events: DefectEvent[]
  nameOf: (id?: string) => string
  timeZone: string
}

/** Everything that happened to a defect, the latest first. */
export default function History({ events, nameOf, timeZone }: Props) {
  return (
    <section>
      <h2>{t('defect.history')}</h2>
      <p className="hint table-hint">{t('defect.history_text')}</p>
      <ol className="changes" reversed>
        {events.map((event, i) => (
          <li key={event.number}>
            <p><strong>{sentence(event, statusBefore(events, i), nameOf)}</strong></p>
            {event.text && <p className="as-written">{event.text}</p>}
            {event.work && <Work work={event.work} />}
            <Photos ids={event.photo_ids} what={t(event.work ? 'defect.photo_work' : 'defect.photo_report')} />
            {event.no_photo_reason && <p className="hint">{noPhotoText(event.no_photo_reason)}</p>}
            <p className="hint">{siteTime(event.at, timeZone)}</p>
          </li>
        )).reverse()}
      </ol>
    </section>
  )
}

const number = new Intl.NumberFormat('en', { maximumFractionDigits: 10 })

function Work({ work }: { work: DefectWork }) {
  const { parts, labor_hours: hours, meter_reading: reading, meter_unit: unit } = work
  const list = parts.map(({ name, quantity }) => t('defect_event.part', { quantity: number.format(quantity), name })).join(', ')
  return (
    <>
      {parts.length > 0 && <p className="as-written">{t('defect_event.parts', { parts: list })}</p>}
      {hours !== undefined && <p>{t('defect_event.labor', { hours: number.format(hours) })}</p>}
      {reading !== undefined && <p>{t('defect_event.meter', { reading: number.format(reading), unit })}</p>}
    </>
  )
}

function statusBefore(events: DefectEvent[], index: number): DefectStatus | undefined {
  return events.slice(0, index).findLast(({ status }) => status)?.status
}

function sentence(event: DefectEvent, before: DefectStatus | undefined, nameOf: Props['nameOf']): string {
  const name = nameOf(event.actor_id)
  switch (event.kind) {
    case DefectEventKind.reported:
      return t('defect_event.reported', { name })
    case DefectEventKind.still_present:
      return t('defect_event.still_present', { name })
    case DefectEventKind.severity_changed:
      return t('defect_event.severity', { name, severity: event.severity && t(`severity.${event.severity}`) })
    case DefectEventKind.assigned:
      if (!event.assignee_id) return t('defect_event.unassigned', { name })
      if (event.assignee_id === event.actor_id) return t('defect_event.took', { name })
      return t('defect_event.assigned', { name, assignee: nameOf(event.assignee_id) })
    case DefectEventKind.commented:
      return t('defect_event.commented', { name })
    case DefectEventKind.work_recorded:
      return t('defect_event.work', { name })
    case DefectEventKind.status_changed:
      switch (event.status) {
        case DefectStatus.in_progress:
          return t(before === DefectStatus.waiting_parts ? 'defect_event.resumed' : 'defect_event.started', { name })
        case DefectStatus.waiting_parts:
          return t('defect_event.paused', { name })
        case DefectStatus.resolved:
          return t('defect_event.resolved', { name })
        case DefectStatus.closed:
          return t('defect_event.closed')
        default:
          return t(before === DefectStatus.in_progress ? 'defect_event.stopped' : 'defect_event.reopened', { name })
      }
  }
}
