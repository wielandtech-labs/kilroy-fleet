// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link, useNavigate, useParams } from 'react-router'
import { createTemplateDraft, InspectionType, type TemplateVersionSummary, type VehicleType } from '../../api/client.gen.ts'
import { call, errorText } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import Pending from '../../components/Pending.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { templatesKey, useTemplateDrafts, useTemplateVersions, useVehicleTypes } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'

/** The draft and the versions of one template. */
export default function TemplatePage() {
  const { typeId, inspectionType } = useParams()
  const types = useVehicleTypes()
  const type = types.data?.find(({ id }) => id === typeId)
  const inspection = Object.values(InspectionType).find((value) => value === inspectionType)
  if (type && inspection) return <Template key={`${type.id} ${inspection}`} type={type} inspection={inspection} />
  if (types.data) return <NotFound />
  return <Page title={t('templates.title')}><Pending error={types.error} retry={types.refetch} /></Page>
}

function Template({ type, inspection }: { type: VehicleType; inspection: InspectionType }) {
  const isAdmin = useIsAdmin()
  const versions = useTemplateVersions()
  const ofType = versions.data?.filter((version) => version.vehicle_type_id === type.id)
  const own = ofType?.filter((version) => version.inspection_type === inspection).reverse()
  const list = useLocalList({ ...versions, data: own }, {}, () => true)
  return (
    <Page
      title={t('templates.name', { type: type.name, inspection: t(`inspection_type.${inspection}`) })}
      actions={<Link to="/templates">{t('templates.back')}</Link>}
    >
      {!type.inspection_types.includes(inspection) && <p className="note">{t('templates.not_used_text')}</p>}
      {isAdmin && ofType && <Draft type={type} inspection={inspection} versions={ofType} />}
      <section>
        <h2>{t('templates.versions')}</h2>
        <Table
          caption={t('templates.versions')} list={list}
          empty={<EmptyState title={t('templates.not_published')}>{t('templates.no_versions_text')}</EmptyState>}
          columns={[
            { header: t('templates.version'), cell: (version) => <Link to={`/templates/versions/${version.id}`}>{t('templates.version_number', { number: version.number })}</Link> },
            { header: t('templates.published_at'), cell: (version) => dateTime(version.published_at) },
            { header: t('vehicle_types.rule_set'), cell: (version) => t(`rule_set.${version.rule_set}`) },
            { header: t('templates.state'), cell: (version) => (version.id === own?.[0].id ? t('templates.is_current') : t('templates.is_replaced')) },
          ]}
        />
      </section>
    </Page>
  )
}

/** Leads to the draft, or starts one. */
function Draft({ type, inspection, versions }: { type: VehicleType; inspection: InspectionType; versions: TemplateVersionSummary[] }) {
  const navigate = useNavigate()
  const drafts = useTemplateDrafts(true)
  const start = useSave({
    save: (from?: TemplateVersionSummary) => call(createTemplateDraft({ vehicle_type_id: type.id, inspection_type: inspection, from_version_id: from?.id })),
    refresh: templatesKey,
  })
  const draft = drafts.data?.find((row) => row.vehicle_type_id === type.id && row.inspection_type === inspection)
  const current = versions.findLast((version) => version.inspection_type === inspection)
  // Copying keeps the zones, and with them the tags, the same in both inspections.
  const others = Object.values(InspectionType).flatMap((other) =>
    versions.findLast((version) => version.inspection_type === other && other !== inspection) ?? [])
  const begin = (from?: TemplateVersionSummary) => {
    if (!start.isPending) start.mutate(from, { onSuccess: ({ id }) => navigate(`/templates/drafts/${id}`) })
  }
  const startFrom = (label: string, from?: TemplateVersionSummary) => (
    <button key={from?.id ?? ''} type="button" aria-disabled={start.isPending} onClick={() => begin(from)}>{label}</button>
  )

  let content
  if (!drafts.data) {
    content = <Pending error={drafts.error} retry={drafts.refetch} />
  } else if (draft) {
    content = (
      <>
        <p>{t('templates.draft_text', { time: dateTime(draft.updated_at) })}</p>
        <div className="buttons"><Link className="button" to={`/templates/drafts/${draft.id}`}>{t('templates.open_draft')}</Link></div>
      </>
    )
  } else if (type.inspection_types.includes(inspection)) {
    content = (
      <>
        <p>{t(current ? 'templates.start_text' : 'templates.start_first_text')}</p>
        <div className="buttons">
          {current ? startFrom(t('templates.start_from_current', { number: current.number }), current) : (
            <>
              {others.map((version) => startFrom(t('templates.start_from_other', { inspection: t(`inspection_type.${version.inspection_type}`), number: version.number }), version))}
              {startFrom(t('templates.start_empty'))}
            </>
          )}
        </div>
      </>
    )
  } else {
    content = <p>{t('templates.no_draft')}</p>
  }
  return (
    <section className="stack">
      <h2>{t('templates.draft')}</h2>
      {start.error && <p className="form-error" role="alert">{errorText(start.error)}</p>}
      {content}
    </section>
  )
}
