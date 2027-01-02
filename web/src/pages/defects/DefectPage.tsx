// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import {
  assignDefect, changeDefectStatus, DefectSeverity, DefectStatus, getDefect, listDefects,
  type Certification, type Defect, type DefectDetail, type Site, type User, type Vehicle,
} from '../../api/client.gen.ts'
import { call, errorText, hasCode } from '../../api/errors.ts'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { limit, readAll, useSites, useVehicles } from '../../lists.ts'
import { hasRole, useSession } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import RoleGate from '../../shell/RoleGate.tsx'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import Photos from '../inspections/Photos.tsx'
import { noPhotoText } from '../inspections/reasons.ts'
import { NotFound } from '../NotFound.tsx'
import CertifyDialog from './CertifyDialog.tsx'
import CommentForm from './CommentForm.tsx'
import { defectKey, defectName, isPending, isShop, listKey, useChange, useNames } from './defects.ts'
import History from './History.tsx'
import ReasonDialog, { type ReasonedChange } from './ReasonDialog.tsx'
import SeverityBadge from './SeverityBadge.tsx'
import WorkForm from './WorkForm.tsx'

/** One defect, with everything that a mechanic needs to repair it. */
export default function DefectPage() {
  const { defectId } = useParams()
  const { data: user } = useSession()
  const detail = useQuery({ queryKey: defectKey(defectId), queryFn: () => call(getDefect(defectId!)) })
  const vehicles = useVehicles()
  const sites = useSites()
  const names = useNames()

  const vehicle = vehicles.data?.find(({ id }) => id === detail.data?.defect.vehicle_id)
  const site = sites.data?.find(({ id }) => id === vehicle?.site_id)
  if (user && detail.data && vehicle && site && names.isReady) {
    return <Detail key={defectId} detail={detail.data} vehicle={vehicle} site={site} user={user} nameOf={names.nameOf} />
  }
  // An address with something else than an ID is a bad request.
  if (hasCode(detail.error, 'not_found') || hasCode(detail.error, 'bad_request')) return <NotFound text={t('not_found.record')} />
  const failed = [detail, vehicles, sites, names.query].filter((query) => query.isError)
  return (
    <Page title={t('defects.title')}>
      <Pending error={failed[0]?.error} retry={() => Promise.all(failed.map((query) => query.refetch()))} />
    </Page>
  )
}

interface Props {
  detail: DefectDetail
  vehicle: Vehicle
  site: Site
  user: User
  nameOf: (id?: string) => string
}

function Detail({ detail, vehicle, site, user, nameOf }: Props) {
  const { defect, events } = detail
  const { state } = useLocation()
  const name = defectName(defect, vehicle.unit_number)
  const canChange = isShop(user)
  return (
    <Page title={name} actions={<Link to={{ pathname: '/defects', search: state?.filters }}>{t('defect.back')}</Link>}>
      {defect.severity === DefectSeverity.safety && isPending(defect) && <p className="note warning">{t('defect.do_not_operate')}</p>}
      <div className="card">
        <p className="badges"><SeverityBadge value={defect.severity} /><StatusBadge kind="defect" value={defect.status} /></p>
        <h2>{t('defect.report')}</h2>
        <p className="as-written">{defect.note}</p>
        <Photos ids={defect.photo_ids} what={t('defect.photo_report')} />
        {defect.no_photo_reason && <p className="hint">{noPhotoText(defect.no_photo_reason)}</p>}
        <dl className="details">
          <div><dt>{t('defect.reported_at')}</dt><dd>{siteTime(defect.reported_at, site.time_zone)}</dd></div>
          <div><dt>{t('defect.reported_by')}</dt><dd>{nameOf(defect.reported_by)}</dd></div>
          <div><dt>{t('defect.vehicle')}</dt><dd><StatusBadge kind="vehicle" value={vehicle.vehicle_status} /></dd></div>
          <div><dt>{t('defect.site')}</dt><dd>{site.name}</dd></div>
          <div><dt>{t('defect.assignee')}</dt><dd>{assigneeText(defect, user, nameOf)}</dd></div>
        </dl>
        <RoleGate roles={['manager', 'mechanic']}><p><Link to={`/vehicles/${vehicle.id}`}>{t('defect.open_vehicle')}</Link></p></RoleGate>
        {defect.inspection_id && (
          <RoleGate roles={['manager']}><p><Link to={`/inspections/${defect.inspection_id}`}>{t('defect.inspection')}</Link></p></RoleGate>
        )}
      </div>
      {canChange && <Progress defect={defect} user={user} />}
      {canChange && isPending(defect) && <WorkForm defect={defect} user={user} meterUnit={vehicle.meter_unit} />}
      <Certifications detail={detail} name={name} user={user} nameOf={nameOf} timeZone={site.time_zone} />
      {defect.component_id && <Earlier defect={defect} timeZone={site.time_zone} />}
      {canChange && <CommentForm defect={defect} user={user} />}
      <History events={events} nameOf={nameOf} timeZone={site.time_zone} />
    </Page>
  )
}

function assigneeText({ assignee_id: assignee }: Defect, user: User, nameOf: Props['nameOf']): string {
  if (!assignee) return t('defect.nobody')
  return assignee === user.id ? t('defect.you') : nameOf(assignee)
}

/** How the user can change the severity, if at all. Only managers and admins can lower it. */
function severityChange({ severity }: Defect, user: User): ReasonedChange | null {
  if (severity === DefectSeverity.minor) return 'raise'
  return hasRole(user, ['manager']) ? 'lower' : null
}

/** What one tap does next in each status. */
const nextStep = {
  [DefectStatus.open]: { to: DefectStatus.in_progress, text: 'defect.start' },
  [DefectStatus.in_progress]: { to: DefectStatus.waiting_parts, text: 'defect.pause' },
  [DefectStatus.waiting_parts]: { to: DefectStatus.in_progress, text: 'defect.resume' },
} as const

function Progress({ defect, user }: { defect: Defect; user: User }) {
  const notify = useNotify()
  const { id, revision, status } = defect
  const move = useChange(
    id,
    (to: 'open' | 'in_progress' | 'waiting_parts') => changeDefectStatus(id, { revision, status: to }),
    (to) => notify({ tone: 'success', text: t(`defect.moved.${to}`) }),
  )
  const assign = useChange(
    id,
    (assignee?: string) => assignDefect(id, { revision, assignee_id: assignee }),
    (assignee) => notify({ tone: 'success', text: t(assignee ? 'defect.assigned_me' : 'defect.unassigned') }),
  )
  const busy = move.isPending || assign.isPending
  const error = move.error ?? assign.error
  const start = (action: () => void) => () => {
    if (busy) return
    move.reset()
    assign.reset()
    action()
  }
  const next = nextStep[status as keyof typeof nextStep]
  const isMine = defect.assignee_id === user.id
  const severity = severityChange(defect, user)
  const [asking, setAsking] = useState<ReasonedChange | null>(null)
  const [changes, setChanges] = useState(0)
  const heading = useRef<HTMLHeadingElement>(null)
  // The button that opened the dialog can be gone, so the keyboard would lose its place.
  useEffect(() => { if (changes > 0) heading.current?.focus() }, [changes])
  return (
    <section>
      <h2 ref={heading} tabIndex={-1}>{t('defect.progress')}</h2>
      {error && <p className="form-error" role="alert">{errorText(error)}</p>}
      {isPending(defect) ? (
        // The buttons stay in place when their text changes, which keeps the keyboard's place.
        <div className="buttons">
          <button type="button" className="primary" aria-disabled={busy} onClick={start(() => move.mutate(next.to))}>{t(next.text)}</button>
          <button type="button" aria-disabled={busy} onClick={start(() => assign.mutate(isMine ? undefined : user.id))}>
            {t(isMine ? 'defect.unassign_me' : 'defect.assign_me')}
          </button>
          {status === DefectStatus.in_progress && (
            <button type="button" aria-disabled={busy} onClick={start(() => move.mutate(DefectStatus.open))}>{t('defect.stop')}</button>
          )}
          {severity && (
            <button type="button" aria-disabled={busy} onClick={start(() => setAsking(severity))}>{t(`defect.${severity}.open`)}</button>
          )}
        </div>
      ) : (
        <div className="stack">
          <p>{t('defect.reopen_when')}</p>
          <div className="buttons">
            <button type="button" onClick={start(() => setAsking('reopen'))}>{t('defect.reopen.open')}</button>
          </div>
        </div>
      )}
      {asking && (
        <ReasonDialog
          change={asking} defect={defect} user={user} onClose={() => setAsking(null)}
          onDone={() => { setAsking(null); setChanges((count) => count + 1) }}
        />
      )}
    </section>
  )
}

interface CertificationsProps {
  detail: DefectDetail
  name: string
  user: User
  nameOf: Props['nameOf']
  timeZone: string
}

function Certifications({ detail: { defect, certifications }, name, user, nameOf, timeZone }: CertificationsProps) {
  const [signing, setSigning] = useState(false)
  const [signed, setSigned] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)
  // The button that opened the dialog is gone, so the keyboard would lose its place.
  useEffect(() => { if (signed) heading.current?.focus() }, [signed])
  const mustCertify = isPending(defect)
  const canCertify = user.permissions.includes('certify_repairs')
  return (
    <section>
      <h2 ref={heading} tabIndex={-1}>{t('defect.certification')}</h2>
      <div className="stack">
        {mustCertify && !canCertify && <p>{t('defect.certify_who')}</p>}
        {mustCertify && canCertify && (
          <>
            <p>{t('defect.certify_text')}</p>
            <div className="buttons">
              <button type="button" className="primary" onClick={() => { setSigned(false); setSigning(true) }}>{t('defect.certify')}</button>
            </div>
          </>
        )}
        {/* Only the last one can count, and only until someone reopens the defect. */}
        {certifications.map((certification, i) => (
          <Signed
            key={certification.id} certification={certification} counts={!mustCertify && i === certifications.length - 1}
            signer={nameOf(certification.signer_id)} timeZone={timeZone}
          />
        )).reverse()}
      </div>
      {signing && (
        <CertifyDialog
          defect={defect} name={name} user={user} onClose={() => setSigning(false)}
          onSigned={() => { setSigning(false); setSigned(true) }}
        />
      )}
    </section>
  )
}

function Signed({ certification, counts, signer, timeZone }: { certification: Certification; counts: boolean; signer: string; timeZone: string }) {
  const { kind, reason, statement, signed_at: signedAt, record_sha256: hash } = certification
  return (
    <div className="card">
      {!counts && <p className="note">{t('defect.no_longer')}</p>}
      <dl className="details">
        <div><dt>{t('defect.certified')}</dt><dd>{t(`defect.kinds.${kind}`)}</dd></div>
        <div><dt>{t('defect.signed_by')}</dt><dd>{signer}</dd></div>
        <div><dt>{t('defect.signed_at')}</dt><dd>{siteTime(signedAt, timeZone)}</dd></div>
        {reason && <div className="wide"><dt>{t('defect.signed_reason')}</dt><dd className="as-written">{reason}</dd></div>}
        <div className="wide"><dt>{t('defect.signed_statement')}</dt><dd className="as-written">{statement}</dd></div>
        <div className="wide"><dt>{t('defect.hash')}</dt><dd>{hash}</dd></div>
      </dl>
    </div>
  )
}

/** What was wrong with this part of the vehicle before, the latest first. */
function Earlier({ defect, timeZone }: { defect: Defect; timeZone: string }) {
  const { id, vehicle_id, component_id, reported_at: to } = defect
  const earlier = useQuery({
    queryKey: [...listKey, 'earlier', id],
    queryFn: async () => {
      const found = await readAll((cursor) => call(listDefects({ limit, cursor, vehicle_id, component_id, to })))
      return found.sort((a, b) => Date.parse(b.reported_at) - Date.parse(a.reported_at))
    },
  })
  return (
    <section>
      <h2>{t('defect.earlier')}</h2>
      {!earlier.data ? <Pending error={earlier.error} retry={earlier.refetch} /> : earlier.data.length === 0 ? <p>{t('defect.no_earlier')}</p> : (
        <ul className="changes">
          {earlier.data.map((one) => (
            <li key={one.id}>
              <p><Link to={`/defects/${one.id}`}>{siteTime(one.reported_at, timeZone)}</Link></p>
              <p className="as-written">{one.note}</p>
              <p className="badges"><SeverityBadge value={one.severity} /><StatusBadge kind="defect" value={one.status} /></p>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
