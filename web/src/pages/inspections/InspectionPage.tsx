// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { Link, useLocation, useParams } from 'react-router'
import {
  getGetInspectionPdfUrl, getInspection, InspectionResult,
  type Inspection, type InspectionAnswer, type Person, type ScanVerdictDetail, type Site, type TemplateVersion, type TemplateZone, type Vehicle, type ZoneScan,
} from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Pending from '../../components/Pending.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { usePeople, useSites, useTemplateVersion, useVehicles } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { siteTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import Photos from './Photos.tsx'
import { flagText, noPhotoText, reasonText } from './reasons.ts'

const clockSkew = 'clock_skew'

/** One submitted inspection, which nobody can change, with what the server made of its scans. */
export default function InspectionPage() {
  const { inspectionId } = useParams()
  const inspection = useQuery({ queryKey: ['inspection', inspectionId], queryFn: () => call(getInspection(inspectionId!)) })
  const version = useTemplateVersion(inspection.data?.record.template_version_id)
  const vehicles = useVehicles()
  const sites = useSites()
  const people = usePeople()

  const vehicle = vehicles.data?.find(({ id }) => id === inspection.data?.record.vehicle_id)
  const site = sites.data?.find(({ id }) => id === vehicle?.site_id)
  if (inspection.data && version.data && vehicle && site && people.data) {
    return <Detail inspection={inspection.data} version={version.data} vehicle={vehicle} site={site} people={people.data} />
  }
  // An address with something else than an ID is a bad request.
  if (hasCode(inspection.error, 'not_found') || hasCode(inspection.error, 'bad_request')) return <NotFound text={t('not_found.record')} />
  const failed = [inspection, version, vehicles, sites, people].filter((query) => query.isError)
  return (
    <Page title={t('inspections.title')}>
      <Pending error={failed[0]?.error} retry={() => Promise.all(failed.map((query) => query.refetch()))} />
    </Page>
  )
}

interface Props {
  inspection: Inspection
  version: TemplateVersion
  vehicle: Vehicle
  site: Site
  people: Person[]
}

function Detail({ inspection, version, vehicle, site, people }: Props) {
  const { record, verification_level: level, amendments } = inspection
  const { state } = useLocation()
  const inspectionName = t(`inspection_type.${inspection.inspection_type}`)
  const nameOf = (personId: string) => people.find(({ id }) => id === personId)?.name ?? t('inspection.unknown_person')
  const hasDefects = record.answers.some(({ defect }) => defect)
  const { signature } = record
  return (
    <Page
      title={t('inspection.name', { unit: vehicle.unit_number, inspection: inspectionName })}
      actions={<div className="buttons">
        <Link to={{ pathname: '/inspections', search: state?.filters }}>{t('inspection.back')}</Link>
        <a className="button" href={getGetInspectionPdfUrl(record.id)} download>{t('inspection.pdf')}</a>
      </div>}
    >
      <div className="card">
        <dl className="details">
          <div><dt>{t('inspections.at')}</dt><dd>{siteTime(inspection.completed_at, inspection.time_zone)}</dd></div>
          <div><dt>{t('inspections.driver')}</dt><dd>{nameOf(signature.signer_id)}</dd></div>
          <div><dt>{t('inspections.site')}</dt><dd>{site.name}</dd></div>
          <div>
            <dt>{t('inspection.template')}</dt>
            <dd><Link to={`/templates/versions/${version.id}`}>{t('inspection.template_version', { name: inspectionName, number: version.number })}</Link></dd>
          </div>
          <div><dt>{t('inspections.result')}</dt><dd><StatusBadge kind="result" value={hasDefects ? InspectionResult.defects : InspectionResult.no_defects} /></dd></div>
          <div className="wide">
            <dt>{t('inspection.verification')}</dt>
            <dd>
              {level && <StatusBadge kind="scan" value={level} />}
              <p>{t(`level_text.${level ?? 'none'}`)}</p>
            </dd>
          </div>
        </dl>
      </div>
      <Times inspection={inspection} timeZone={inspection.time_zone} />
      <section>
        <h2>{t('inspection.zones')}</h2>
        <p className="hint">{t('inspection.zones_text')}</p>
        <ol className="zones">
          {version.zones.map((zone) => <Zone key={zone.id} zone={zone} inspection={inspection} timeZone={inspection.time_zone} />)}
        </ol>
      </section>
      <section>
        <h2>{t('inspection.signature')}</h2>
        <div className="card">
          <dl className="details">
            <div><dt>{t('inspection.signer')}</dt><dd>{nameOf(signature.signer_id)}</dd></div>
            <div className="wide"><dt>{t('inspection.statement')}</dt><dd className="as-written">{signature.statement}</dd></div>
            <div className="wide"><dt>{t('inspection.hash')}</dt><dd>{inspection.record_sha256}</dd></div>
          </dl>
        </div>
      </section>
      <section>
        <h2>{t('inspection.amendments')}</h2>
        {amendments.length === 0 ? <p>{t('inspection.no_amendments')}</p> : (
          <ol className="changes">
            {amendments.map(({ id, author_id, created_at, text }) => (
              <li key={id}>
                <p className="as-written">{text}</p>
                <p className="hint">{t('inspection.amendment_by', { name: nameOf(author_id), time: siteTime(created_at, inspection.time_zone) })}</p>
              </li>
            ))}
          </ol>
        )}
      </section>
    </Page>
  )
}

function Times({ inspection, timeZone }: { inspection: Inspection; timeZone: string }) {
  const show = (time: string) => siteTime(time, timeZone, { seconds: true })
  const behind = Date.parse(inspection.received_at) - Date.parse(inspection.phone_time_at_sync)
  const count = Math.round(Math.abs(behind) / 60_000)
  return (
    <section>
      <h2>{t('inspection.times')}</h2>
      {/* The clock was read once for the whole inspection, so every scan has this flag or none does. */}
      {inspection.verdicts.some(({ flags }) => flags.includes(clockSkew)) && (
        <p className="note warning"><strong>{t('inspection.check')}</strong> {flagText(clockSkew)}</p>
      )}
      <div className="card">
        <dl className="details">
          <div><dt>{t('inspection.signed_phone')}</dt><dd>{show(inspection.record.signature.signed_at)}</dd></div>
          <div><dt>{t('inspection.signed_corrected')}</dt><dd>{show(inspection.completed_at)}</dd></div>
          <div><dt>{t('inspection.sent_phone')}</dt><dd>{show(inspection.phone_time_at_sync)}</dd></div>
          <div><dt>{t('inspection.received')}</dt><dd>{show(inspection.received_at)}</dd></div>
        </dl>
        <p className="hint">
          {count === 0 ? t('inspection.clock_same') : t(behind > 0 ? 'inspection.clock_behind' : 'inspection.clock_ahead', { count })}
          {' '}{t('inspection.times_text')}
        </p>
      </div>
    </section>
  )
}

function Zone({ zone, inspection, timeZone }: { zone: TemplateZone; inspection: Inspection; timeZone: string }) {
  const { record, verdicts, unscanned_zone_ids: unscanned } = inspection
  const scans = record.scans.filter((scan) => scan.zone_id === zone.id)
  return (
    <li className="zone">
      <h3>{zone.name}</h3>
      {unscanned.includes(zone.id) && (
        <div className="scan">
          <p><StatusBadge kind="scan" value="unverified" /></p>
          <p>{t('inspection.not_scanned')}</p>
        </div>
      )}
      {!zone.requires_scan && scans.length === 0 && <p className="hint">{t('templates.no_scan')}</p>}
      {scans.map((scan) => (
        <Scan key={scan.id} scan={scan} zoneName={zone.name} verdict={verdicts.find(({ scan_id }) => scan_id === scan.id)!} timeZone={timeZone} />
      ))}
      <ul className="components">
        {zone.components.map((component) => (
          <Answer key={component.id} name={component.name} answer={record.answers.find(({ component_id }) => component_id === component.id)} />
        ))}
      </ul>
    </li>
  )
}

function Scan({ scan, zoneName, verdict, timeZone }: { scan: ZoneScan; zoneName: string; verdict: ScanVerdictDetail; timeZone: string }) {
  const flags = verdict.flags.filter((flag) => flag !== clockSkew) // which the times explain
  return (
    <div className="scan">
      <p><StatusBadge kind="scan" value={verdict.verdict} /> <strong>{t(`scan_method.${scan.method}`)}</strong></p>
      {verdict.reasons.length === 0 && <p>{t(`scan_text.${verdict.verdict}`)}</p>}
      {verdict.reasons.map((reason) => <p key={reason}>{reasonText(reason)}</p>)}
      {flags.map((flag) => <p key={flag} className="note warning"><strong>{t('inspection.check')}</strong> {flagText(flag)}</p>)}
      <dl className="details">
        <div><dt>{t('inspection.scan_phone')}</dt><dd>{siteTime(scan.phone_time, timeZone, { seconds: true })}</dd></div>
        <div><dt>{t('inspection.scan_corrected')}</dt><dd>{siteTime(verdict.scanned_at, timeZone, { seconds: true })}</dd></div>
      </dl>
      <Photos ids={scan.photo_ids} what={t('inspection.photo_scan', { zone: zoneName })} />
    </div>
  )
}

function Answer({ name, answer }: { name: string; answer?: InspectionAnswer }) {
  const defect = answer?.defect
  return (
    <li>
      <div className="component-text">
        <p className="component-name">{name}</p>
        {defect && <p className="as-written">{defect.note}</p>}
        {defect?.existing_defect_id && <p className="hint">{t('inspection.existing_defect')}</p>}
        {defect && <Photos ids={defect.photo_ids} what={name} />}
        {defect?.no_photo_reason && <p className="hint">{noPhotoText(defect.no_photo_reason)}</p>}
      </div>
      {answer && (defect ? <span className="badge warning">{t('answer.defect')}</span> : <span>{t(`answer.${answer.result}`)}</span>)}
    </li>
  )
}
