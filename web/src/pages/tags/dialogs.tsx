// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useRef } from 'react'
import { useForm } from 'react-hook-form'
import {
  assignTag, createTags, LabelSize, printTagLabels, replaceTag, retireTag, type Tag, type Vehicle, type VehicleZone,
} from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, isFilled, SelectField, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { tagsKey, useSpareTags } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { t } from '../../text/index.ts'

/** The part of the public ID that is printed on the label. */
export function tagCode({ public_id }: Tag): string {
  return `${public_id.slice(0, 4)} ${public_id.slice(4, 8)}`
}

/**
 * Whether a search text is how the code on the label, or the whole public ID, starts. Shorter
 * texts would find tags by chance, because the ID is random. Spaces do not count.
 */
export function hasCode({ public_id }: Tag, search: string): boolean {
  const code = search.replace(/\s/g, '').toLowerCase()
  return code.length >= 4 && public_id.startsWith(code)
}

const newTag = 'new'

/** Puts a tag in a zone, in place of the one that is there, if any. */
export function AssignDialog({ vehicle, zone, onClose }: { vehicle: Vehicle; zone: VehicleZone; onClose: () => void }) {
  const notify = useNotify()
  const client = useQueryClient()
  const spare = useSpareTags()
  const created = useRef<string>(undefined) // kept for another try if the server refuses the rest
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { tag: newTag, reason: '' } })
  const names = { unit: vehicle.unit_number, zone: zone.name }
  const save = useSave({
    save: async ({ tag, reason }: { tag: string; reason: string }) => {
      if (tag === newTag) {
        created.current ??= (await call(createTags({ count: 1 }))).items[0].id
        tag = created.current
        // If the server refuses the rest, this is one more spare tag.
        void client.invalidateQueries({ queryKey: tagsKey })
      }
      return zone.tag
        ? call(replaceTag(zone.tag.id, { new_tag_id: tag, reason }))
        : call(assignTag(tag, { vehicle_id: vehicle.id, zone_id: zone.zone_id }))
    },
    refresh: tagsKey,
    onSaved: () => notify({ tone: 'success', text: t('tags.assigned', names) }),
  })
  const options = [
    { value: newTag, label: t('tags.new_tag') },
    ...(spare.data ?? []).map((tag) => ({ value: tag.id, label: tagCode(tag) })),
  ]
  return (
    <Dialog title={t(zone.tag ? 'tags.replace_named' : 'tags.assign_named', names)} onClose={onClose}>
      <Form
        submit={t(zone.tag ? 'tags.replace' : 'tags.assign')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        {zone.tag && <p>{t('tags.replace_text')}</p>}
        <SelectField
          label={t('tags.choose_tag')} hint={t('tags.choose_hint')} options={options}
          error={errors.tag?.message} {...register('tag', { required: t('form.required') })}
        />
        {zone.tag && (
          <TextField
            label={t('tags.reason')} hint={t('tags.reason_hint')} maxLength={200}
            error={errors.reason?.message} {...register('reason', { validate: isFilled })}
          />
        )}
      </Form>
    </Dialog>
  )
}

export function RetireDialog({ tag, title, onClose }: { tag: Tag; title: string; onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { reason: '' } })
  const save = useSave({
    save: (values: { reason: string }) => call(retireTag(tag.id, values)),
    refresh: tagsKey,
    onSaved: () => notify({ tone: 'success', text: t('tags.is_retired') }),
  })
  return (
    <Dialog title={title} onClose={onClose}>
      <Form
        submit={t('tags.retire')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t('tags.retire_text')}</p>
        <TextField
          label={t('tags.reason')} hint={t('tags.reason_hint')} maxLength={200}
          error={errors.reason?.message} {...register('reason', { validate: isFilled })}
        />
      </Form>
    </Dialog>
  )
}

const mostLabels = 1000 // that the server puts in one file

/** Makes a PDF of labels. The note says which tags these are. */
export function PrintDialog({ tags, note, onClose }: { tags: Tag[]; note?: string; onClose: () => void }) {
  const { register, handleSubmit } = useForm({ defaultValues: { size: LabelSize.square_2in as LabelSize } })
  const print = useMutation({
    mutationFn: ({ size }: { size: LabelSize }) => call(printTagLabels({ size, tag_ids: tags.map((tag) => tag.id) })),
    onSuccess: (file) => download(file, 'tag-labels.pdf'),
  })
  const text = tags.length > mostLabels ? t('tags.print_many') : t('tags.print_text', { count: tags.length })
  if (tags.length === 0 || tags.length > mostLabels) {
    return <Dialog title={t('tags.print')} onClose={onClose}><p>{text}</p></Dialog>
  }
  return (
    <Dialog title={t('tags.print')} onClose={onClose}>
      <Form
        submit={t('tags.download')} busy={print.isPending} error={print.error} onSubmit={handleSubmit((values) => print.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{text} {note}</p>
        <SelectField
          label={t('tags.print_size')} hint={t('tags.print_hint')} required
          options={Object.values(LabelSize).map((value) => ({ value, label: t(`tags.size.${value}`) }))} {...register('size', { required: true })}
        />
      </Form>
    </Dialog>
  )
}

function download(file: Blob, name: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(file)
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 60_000) // some browsers read it only after a while
}
