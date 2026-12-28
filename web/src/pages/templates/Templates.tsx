// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import { InspectionType, type TemplateDraftSummary, type TemplateVersionSummary, type VehicleType } from '../../api/client.gen.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { Table, useLocalList, type Column } from '../../components/Table.tsx'
import { contains, useTemplateDrafts, useTemplateVersions, useVehicleTypes } from '../../lists.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

interface Row {
  id: string
  type: VehicleType
  inspection: InspectionType
  current?: TemplateVersionSummary
  draft?: TemplateDraftSummary
}

/** Lists the template of each vehicle type and inspection type, including those that are still missing. */
export default function Templates() {
  const isAdmin = useIsAdmin()
  const [filters, setFilters] = useFilters(['q'])
  const types = useVehicleTypes()
  const versions = useTemplateVersions()
  const drafts = useTemplateDrafts(isAdmin)
  const queries = [types, versions, ...(isAdmin ? [drafts] : [])]

  const rows = types.data && versions.data && (drafts.data || !isAdmin) && types.data.flatMap((type) =>
    Object.values(InspectionType).flatMap((inspection): Row[] => {
      const isThis = (row: TemplateDraftSummary | TemplateVersionSummary) => row.vehicle_type_id === type.id && row.inspection_type === inspection
      const current = versions.data.findLast(isThis)
      const draft = drafts.data?.find(isThis)
      // A type can lose an inspection that it has templates for.
      if (!type.inspection_types.includes(inspection) && !current && !draft) return []
      return [{ id: `${type.id}/${inspection}`, type, inspection, current, draft }]
    }))
  const all = {
    data: rows || undefined,
    error: queries.find((query) => query.error)?.error ?? null,
    refetch: () => Promise.all(queries.filter((query) => query.isError).map((query) => query.refetch())),
  }
  const list = useLocalList(all, filters, ({ type }) => contains(filters.q, type.name))

  const columns: Column<Row>[] = [
    {
      header: t('templates.template'),
      cell: ({ id, type, inspection }) => (
        <>
          <Link to={`/templates/${id}`}>{t('templates.name', { type: type.name, inspection: t(`inspection_type.${inspection}`) })}</Link>
          {!type.inspection_types.includes(inspection) && <p className="hint">{t('templates.not_used')}</p>}
        </>
      ),
    },
    {
      header: t('templates.current'),
      cell: ({ current }) => (current
        ? t('templates.published', { number: current.number, time: dateTime(current.published_at) })
        : t('templates.not_published')),
    },
  ]
  if (isAdmin) {
    columns.push({
      header: t('templates.draft'),
      cell: ({ draft }) => (draft
        ? <Link to={`/templates/drafts/${draft.id}`}>{t('templates.draft_saved', { time: dateTime(draft.updated_at) })}</Link>
        : t('templates.no_draft')),
    })
  }
  return (
    <Page title={t('templates.title')}>
      <Filters filters={[{ name: 'q', label: t('templates.search'), type: 'search' }]} values={filters} onChange={setFilters} />
      <Table
        caption={t('templates.title')} list={list} columns={columns}
        empty={types.data?.length === 0 && (
          <EmptyState title={t('vehicle_types.empty')} action={<Link to="/vehicle-types">{t('vehicle_types.title')}</Link>}>{t('templates.empty_text')}</EmptyState>
        )}
      />
    </Page>
  )
}
