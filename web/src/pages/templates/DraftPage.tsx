// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import {
  getTemplateDraft, getTemplateDraftCoverage, getTemplateVersion, InspectionType, listTemplateDrafts, listTemplateVersions,
  publishTemplateDraft, saveTemplateDraft,
  type FmcsaItem, type TemplateDraft, type TemplateVersion, type VehicleType,
} from '../../api/client.gen.ts'
import { call, errorText, hasCode } from '../../api/errors.ts'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { limit, readAll, tagsKey, templatesKey, useVehicleTypes } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import Changes from './Changes.tsx'
import { compare } from './compare.ts'
import { asPublished, isSame, toContent, toInput, withSavedIds, withSharedIds, type Stored } from './content.ts'
import Coverage from './Coverage.tsx'
import Preview from './Preview.tsx'
import PublishDialog from './PublishDialog.tsx'
import ZoneEditor from './ZoneEditor.tsx'

interface Loaded {
  draft: TemplateDraft
  /** Whether the server checks this template against the FMCSA items. */
  checked: boolean
  previous?: TemplateVersion
  /** The other templates of the vehicle type that share its zones, the previous version first. */
  others: Stored[]
}

async function load(id: string): Promise<Loaded> {
  const draft = await call(getTemplateDraft(id))
  const vehicle_type_id = draft.vehicle_type_id
  const [{ checked }, versions, drafts] = await Promise.all([
    call(getTemplateDraftCoverage(id)),
    readAll((cursor) => call(listTemplateVersions({ vehicle_type_id, limit, cursor }))),
    readAll((cursor) => call(listTemplateDrafts({ vehicle_type_id, limit, cursor }))),
  ])
  const inspections = [draft.inspection_type, ...Object.values(InspectionType).filter((type) => type !== draft.inspection_type)]
  const current = await Promise.all(inspections
    .flatMap((type) => versions.findLast((version) => version.inspection_type === type) ?? [])
    .map((version) => call(getTemplateVersion(version.id))))
  const otherDrafts = await Promise.all(drafts.filter((other) => other.id !== id).map((other) => call(getTemplateDraft(other.id))))
  return {
    draft, checked, previous: current.find((version) => version.inspection_type === draft.inspection_type),
    others: [...current, ...otherDrafts],
  }
}

/** Edits a draft. Changes stay in the browser until they are saved. */
export default function DraftPage() {
  const { draftId } = useParams()
  const types = useVehicleTypes()
  // Read only when the page opens or on request, because the editor holds unsaved changes.
  const loaded = useQuery({ queryKey: ['template-draft', draftId], queryFn: () => load(draftId!), staleTime: Infinity, gcTime: 0 })
  const type = types.data?.find(({ id }) => id === loaded.data?.draft.vehicle_type_id)
  if (loaded.data && type) {
    return <Editor key={`${draftId} ${loaded.dataUpdatedAt}`} {...loaded.data} type={type} reload={() => loaded.refetch()} />
  }
  if (hasCode(loaded.error, 'not_found')) return <NotFound />
  return (
    <Page title={t('templates.title')}>
      <Pending error={loaded.error ?? types.error} retry={() => (loaded.error ? loaded : types).refetch()} />
    </Page>
  )
}

function Editor({ draft, checked, previous, others, type, reload }: Loaded & { type: VehicleType; reload: () => unknown }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const notify = useNotify()
  const [content, setContent] = useState(() => toContent(draft))
  const [saved, setSaved] = useState({ content, revision: draft.revision })
  const [formOpen, setFormOpen] = useState(false) // what is typed there is not in the content yet
  const [publishing, setPublishing] = useState(false)
  const isChanged = !isSame(content, saved.content)

  /** Saves what has changed, and returns the revision that the draft then has. */
  async function saveChanges(): Promise<number> {
    if (!isChanged) return saved.revision
    const sent = withSharedIds(content, others)
    const answer = await call(saveTemplateDraft(draft.id, { ...toInput(sent), revision: saved.revision }))
    // The user can go on editing in the meantime.
    setContent((now) => withSavedIds(now, sent, answer))
    setSaved({ content: withSavedIds(sent, sent, answer), revision: answer.revision })
    void client.invalidateQueries({ queryKey: templatesKey })
    return answer.revision
  }
  const save = useMutation({ mutationFn: saveChanges })
  const publish = useMutation({
    mutationFn: async (confirmed: FmcsaItem[]) => {
      const revision = await saveChanges()
      return call(publishTemplateDraft(draft.id, { revision, confirmed_uncovered_items: confirmed }))
    },
    onSuccess: async (version) => {
      void client.invalidateQueries({ queryKey: tagsKey }) // they list the zones of published templates
      await client.invalidateQueries({ queryKey: templatesKey })
      notify({ tone: 'success', text: t('publish.done', { name, number: version.number }) })
      setPublishing(false)
      await navigate(`/templates/versions/${version.id}`, { replace: true }) // the draft is gone
    },
  })

  const name = t('templates.name', { type: type.name, inspection: t(`inspection_type.${draft.inspection_type}`) })
  const comparable = asPublished(withSharedIds(content, others), type.rule_set)
  return (
    <Page title={t('templates.draft_title', { name })} actions={<Link to={`/templates/${type.id}/${draft.inspection_type}`}>{t('templates.back_to', { name })}</Link>}>
      <div className="save-bar">
        <output>{t(isChanged ? 'templates.unsaved' : 'templates.all_saved')}</output>
        <div className="buttons">
          <button type="button" className="primary" aria-disabled={!isChanged || save.isPending} onClick={() => { if (isChanged && !save.isPending) save.mutate() }}>
            {t('templates.save')}
          </button>
          <button type="button" aria-disabled={save.isPending} onClick={() => { if (!save.isPending) { publish.reset(); setPublishing(true) } }}>{t('publish.open')}</button>
        </div>
      </div>
      {save.error && (
        <div className="form-error" role="alert">
          <p>{errorText(save.error)}</p>
          {hasCode(save.error, 'draft_changed') && <button type="button" onClick={() => void reload()}>{t('templates.reload')}</button>}
        </div>
      )}
      <div className="editor">
        <Coverage content={content} checked={checked} onChange={setContent} onFormOpen={setFormOpen} />
        <div>
          <ZoneEditor content={content} checked={checked} onChange={setContent} onFormOpen={setFormOpen} />
          <section>
            <h2>{previous ? t('changes.title', { number: previous.number }) : t('changes.title_first')}</h2>
            {previous ? <Changes changes={compare(toContent(previous), comparable)} /> : <p>{t('changes.first')}</p>}
          </section>
        </div>
        <section>
          <h2>{t('preview.title')}</h2>
          <p className="hint">{t('preview.text')}</p>
          <Preview content={content} />
        </section>
      </div>
      {publishing && (
        <PublishDialog
          content={content} checked={checked} type={type} number={(previous?.number ?? 0) + 1}
          publish={publish} onClose={() => setPublishing(false)}
        />
      )}
      <LeaveGuard unsaved={isChanged || formOpen} />
    </Page>
  )
}
