// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import {
  getTemplateDraft, getTemplateDraftCoverage, getTemplateVersion, InspectionType, listTemplateDrafts, listTemplateVersions,
  publishTemplateDraft, saveTemplateDraft,
  type FmcsaItem, type TemplateDraft, type TemplateVersion, type User, type VehicleType,
} from '../../api/client.gen.ts'
import { call, errorText, hasCode } from '../../api/errors.ts'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { limit, readAll, tagsKey, templatesKey, useVehicleTypes } from '../../lists.ts'
import { sessionKey, useSession } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import Changes from './Changes.tsx'
import { compare } from './compare.ts'
import { asPublished, isSame, toContent, toInput, withSavedIds, withSharedIds, type Content, type Stored } from './content.ts'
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

interface Editing {
  content: Content
  /** What the server has, as far as this page knows. */
  saved: { content: Content; revision: number }
}

/** Unsaved changes of someone whose session ended, for when they sign in again on this page. */
let interrupted: Editing & { userId?: string; draftId: string } | null = null

/** Edits a draft. Changes stay in the browser until they are saved. */
export default function DraftPage() {
  const { draftId } = useParams()
  const types = useVehicleTypes()
  // Read only when the page opens or on request, because the editor holds unsaved changes.
  const loaded = useQuery({ queryKey: ['template-draft', draftId], queryFn: () => load(draftId!), staleTime: Infinity, gcTime: 0 })
  const type = types.data?.find(({ id }) => id === loaded.data?.draft.vehicle_type_id)
  if (hasCode(loaded.error, 'not_found')) return <NotFound />
  if (loaded.data && type) {
    return (
      <Editor
        key={`${draftId} ${loaded.dataUpdatedAt}`} {...loaded.data} type={type}
        reload={() => loaded.refetch()} reloadError={loaded.error}
      />
    )
  }
  return (
    <Page title={t('templates.title')}>
      <Pending error={loaded.error ?? types.error} retry={() => (loaded.error ? loaded : types).refetch()} />
    </Page>
  )
}

interface Props extends Loaded {
  type: VehicleType
  /** Reads the draft again, which replaces the editor and what is in it. */
  reload: () => unknown
  reloadError: Error | null
}

function Editor({ draft, checked, previous, others, type, reload, reloadError }: Props) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const notify = useNotify()
  const session = useSession()
  const [userId] = useState(session.data?.id) // whose changes these are, even when the session ends
  const [start] = useState((): Editing => {
    if (interrupted?.draftId === draft.id && interrupted.userId === userId) return interrupted
    const content = toContent(draft)
    return { content, saved: { content, revision: draft.revision } }
  })
  const [content, setContent] = useState(start.content)
  const [saved, setSaved] = useState(start.saved)
  const [formOpen, setFormOpen] = useState(false) // what is typed there is not in the content yet
  const [publishing, setPublishing] = useState(false)
  const isChanged = !isSame(content, saved.content)

  // When the session ends, the sign-in page replaces this one without asking.
  const latest = useRef({ content, saved })
  useEffect(() => { latest.current = { content, saved } })
  useEffect(() => {
    interrupted = null
    return () => {
      const isSignedIn = client.getQueryData<User | null>(sessionKey)?.id === userId
      if (!isSignedIn && !isSame(latest.current.content, latest.current.saved.content)) {
        interrupted = { ...latest.current, userId, draftId: draft.id }
      }
    }
  }, [client, userId, draft.id])

  /** Saves what has changed, and returns the revision that the draft then has. */
  async function saveChanges(): Promise<number> {
    const sent = withSharedIds(content, others)
    if (isSame(sent, saved.content)) return saved.revision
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
    onError: (error) => {
      if (hasCode(error, 'draft_changed')) setPublishing(false) // the page says what to do
    },
    // Runs even if the page is gone by then, so closing and navigating belong in onPublished.
    onSuccess: async (version) => {
      void client.invalidateQueries({ queryKey: tagsKey }) // they list the zones of published templates
      await client.invalidateQueries({ queryKey: templatesKey })
      notify({ tone: 'success', text: t('publish.done', { name, number: version.number }) })
    },
  })

  const name = t('templates.name', { type: type.name, inspection: t(`inspection_type.${draft.inspection_type}`) })
  const problem = hasCode(publish.error, 'draft_changed') ? publish.error : save.error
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
      {problem && (
        <div className="form-error" role="alert">
          <p>{errorText(problem)}</p>
          {hasCode(problem, 'draft_changed') && <button type="button" onClick={() => void reload()}>{t('templates.reload')}</button>}
          {reloadError && <p>{errorText(reloadError)}</p>}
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
          publish={publish} onClose={() => { if (!publish.isPending) setPublishing(false) }}
          onPublished={({ id }) => {
            setPublishing(false)
            void navigate(`/templates/versions/${id}`, { replace: true }) // the draft is gone
          }}
        />
      )}
      <LeaveGuard unsaved={isChanged || formOpen} />
    </Page>
  )
}
