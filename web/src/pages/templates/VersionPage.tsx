// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { getTemplateVersion, type TemplateVersion } from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Pending from '../../components/Pending.tsx'
import { useTemplateVersions, useVehicleTypes } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import Changes from './Changes.tsx'
import { compare } from './compare.ts'
import ComponentSummary from './ComponentSummary.tsx'
import { toContent } from './content.ts'
import Preview from './Preview.tsx'

function useVersion(id?: string) {
  return useQuery({
    queryKey: ['template-version', id], queryFn: () => call(getTemplateVersion(id!)), enabled: !!id,
    staleTime: Infinity, // a version never changes
  })
}

/** One published version, which nobody can change, and how it differs from the one before. */
export default function VersionPage() {
  const { versionId } = useParams()
  const version = useVersion(versionId)
  if (version.data) return <Version key={version.data.id} version={version.data} />
  if (hasCode(version.error, 'not_found')) return <NotFound />
  return <Page title={t('templates.title')}><Pending error={version.error} retry={version.refetch} /></Page>
}

function Version({ version }: { version: TemplateVersion }) {
  const { vehicle_type_id: typeId, inspection_type: inspection, number } = version
  const types = useVehicleTypes()
  const type = types.data?.find(({ id }) => id === typeId)
  const content = toContent(version)
  if (!type) return <Page title={t('templates.title')}><Pending error={types.error} retry={types.refetch} /></Page>
  const name = t('templates.name', { type: type.name, inspection: t(`inspection_type.${inspection}`) })
  return (
    <Page
      title={t('templates.version_title', { name, number })}
      actions={<Link to={`/templates/${typeId}/${inspection}`}>{t('templates.back_to', { name })}</Link>}
    >
      <p>{t('templates.version_text', { time: dateTime(version.published_at), rules: t(`rule_set.${version.rule_set}`) })}</p>
      <div className="editor">
        <div>
          {number > 1 && <Difference version={version} />}
          <section>
            <h2>{t('templates.contents')}</h2>
            <ol className="zones">
              {content.zones.map((zone) => (
                <li key={zone.key} className="zone">
                  <h3>{zone.name}</h3>
                  {!zone.requires_scan && <p className="hint">{t('templates.no_scan')}</p>}
                  <ol className="components">
                    {zone.components.map((component) => <li key={component.key}><ComponentSummary component={component} /></li>)}
                  </ol>
                </li>
              ))}
            </ol>
          </section>
          {content.not_applicable_items.length > 0 && (
            <section>
              <h2>{t('coverage.not_applicable')}</h2>
              <ul className="items">
                {content.not_applicable_items.map(({ item, reason }) => <li key={item}><p><strong>{t(`fmcsa_item.${item}`)}</strong> {reason}</p></li>)}
              </ul>
            </section>
          )}
        </div>
        <section>
          <h2>{t('preview.title')}</h2>
          <Preview content={content} />
        </section>
      </div>
    </Page>
  )
}

function Difference({ version }: { version: TemplateVersion }) {
  const versions = useTemplateVersions()
  const number = version.number - 1
  const previousId = versions.data?.find((other) =>
    other.vehicle_type_id === version.vehicle_type_id && other.inspection_type === version.inspection_type && other.number === number)?.id
  const previous = useVersion(previousId)
  return (
    <section>
      <h2>{t('changes.title', { number })}</h2>
      {previous.data ? (
        <>
          {previous.data.rule_set !== version.rule_set && (
            <p className="note">{t('changes.rule_set', { before: t(`rule_set.${previous.data.rule_set}`), after: t(`rule_set.${version.rule_set}`) })}</p>
          )}
          <Changes changes={compare(toContent(previous.data), toContent(version))} />
        </>
      ) : <Pending error={versions.error ?? previous.error} retry={() => (versions.error ? versions : previous).refetch()} />}
    </section>
  )
}
