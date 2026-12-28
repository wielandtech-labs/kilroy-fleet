// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { Link } from 'react-router'
import { createTags, type Tag } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { Form, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { tagsKey, useSpareTags } from '../../lists.ts'
import { useSave } from '../../save.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { PrintDialog, RetireDialog, tagCode } from './dialogs.tsx'

/** The tags that were made in advance, for labels that are assigned after printing. */
export default function SpareTags() {
  const [open, setOpen] = useState<'create' | 'print' | Tag | null>(null)
  const tags = useSpareTags()
  const [filters, setFilters] = useFilters(['batch'])
  const batches = new Map<string, number>() // the tags of a batch have the same time
  for (const { created_at } of tags.data ?? []) batches.set(created_at, (batches.get(created_at) ?? 0) + 1)
  // A batch that is used up has no option, so the filter shows "All".
  const batch = batches.has(filters.batch) ? filters.batch : ''
  const isWanted = (tag: Tag) => !batch || tag.created_at === batch
  const list = useLocalList(tags, { batch }, isWanted)
  return (
    <Page
      title={t('spare.title')}
      actions={
        <div className="buttons">
          <Link className="button" to="/tags">{t('spare.back')}</Link>
          {!!tags.data?.length && <button type="button" onClick={() => setOpen('print')}>{t('tags.print')}</button>}
          <button type="button" className="primary" onClick={() => setOpen('create')}>{t('spare.create')}</button>
        </div>
      }
    >
      <p className="note">{t('spare.intro')}</p>
      <Filters
        filters={[{
          name: 'batch', label: t('spare.batch'), type: 'select',
          options: [...batches].reverse().map(([time, count]) => ({ value: time, label: t('spare.batch_option', { time: dateTime(time), count }) })),
        }]}
        values={{ batch }} onChange={setFilters}
      />
      <Table
        caption={t('spare.title')} list={list}
        empty={tags.data?.length === 0 && <EmptyState title={t('spare.empty')}>{t('spare.empty_text')}</EmptyState>}
        columns={[
          { header: t('tags.code'), cell: tagCode },
          { header: t('tags.created'), cell: (tag) => dateTime(tag.created_at) },
          {
            header: t('table.actions'),
            cell: (tag) => (
              <button type="button" aria-label={t('tags.retire_code', { code: tagCode(tag) })} onClick={() => setOpen(tag)}>{t('tags.retire')}</button>
            ),
          },
        ]}
      />
      {open === 'create' && <CreateDialog onClose={() => setOpen(null)} />}
      {open === 'print' && <PrintDialog tags={(tags.data ?? []).filter(isWanted)} onClose={() => setOpen(null)} />}
      {open && typeof open === 'object' && (
        <RetireDialog tag={open} title={t('tags.retire_code', { code: tagCode(open) })} onClose={() => setOpen(null)} />
      )}
    </Page>
  )
}

function CreateDialog({ onClose }: { onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { count: '12' } }) // a sheet of labels
  const save = useSave({
    save: ({ count }: { count: string }) => call(createTags({ count: Number(count) })),
    refresh: tagsKey,
    onSaved: ({ items }) => notify({ tone: 'success', text: t('spare.created', { count: items.length }) }),
  })
  const isInRange = (count: string) => (/^\d+$/.test(count.trim()) && Number(count) >= 1 && Number(count) <= 200) || t('spare.count_range')
  return (
    <Dialog title={t('spare.create')} onClose={onClose}>
      <Form
        submit={t('spare.create')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField
          label={t('spare.count')} hint={t('spare.count_hint')} inputMode="numeric"
          error={errors.count?.message} {...register('count', { validate: isInRange })}
        />
      </Form>
    </Dialog>
  )
}
