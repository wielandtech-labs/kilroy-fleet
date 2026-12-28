// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useFieldArray, useForm, useWatch } from 'react-hook-form'
import { recordDefectWork, type Defect, type MeterUnit, type User } from '../../api/client.gen.ts'
import { errorText, mayHaveWorked } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, isFilled, TextAreaField, TextField } from '../../components/Form.tsx'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { deleteDraft, draftKey, readDraft, useDraft } from '../../drafts.ts'
import { sendPhoto } from '../../photos.ts'
import { t } from '../../text/index.ts'
import { Photo } from '../inspections/Photos.tsx'
import { useChange } from './defects.ts'

interface Values {
  description: string
  parts: { name: string; quantity: string }[]
  hours: string
  meter: string
  photos: { id: string; sentAt: number }[]
  /**
   * The defect's revision when these notes were sent, until the server says no. If the answer got
   * lost, sending them again with this revision cannot record them twice.
   */
  revision: number | null
}

const empty: Values = { description: '', parts: [], hours: '', meter: '', photos: [], revision: null }
const mostHours = 1000
const mostMeter = 1e9
const mostParts = 100
// The server deletes photos that no record names 7 days after they were sent.
const photosLast = 6 * 24 * 60 * 60_000

/** Numbers are typed as text, because browsers silently empty a number field that they cannot read. */
const isNumber = (text: string) => /^(\d+\.?\d*|\.\d+)$/.test(text.trim())
const numberUpTo = (most: number) => (text: string) =>
  text.trim() === '' || (isNumber(text) && Number(text) <= most) || t('defect.number_up_to', { most: most.toLocaleString('en') })
const isQuantity = (text: string) => (isNumber(text) && Number(text) > 0 && Number(text) <= 1e6) || t('defect.quantity_range')
const optionalNumber = (text: string) => (text.trim() === '' ? undefined : Number(text))

/** What to keep while it is not recorded. */
function unrecorded(values: Values): Values | null {
  const { description, parts, hours, meter, photos, revision } = values
  const isUsed = description || hours || meter || parts.length > 0 || photos.length > 0
  return isUsed ? { description, parts, hours, meter, photos, revision } : null
}

const workKey = (user: User, defect: Defect) => draftKey('work', user.id, defect.id)

/** Whether the user typed something here that they did not record. */
export function hasUnrecordedWork(user: User, defect: Defect): boolean {
  return Object.keys(readDraft<Values>(workKey(user, defect))).length > 0
}

/** Records work on a defect. What is typed survives closing the page. Give it a key per defect. */
export default function WorkForm({ defect, user, meterUnit }: { defect: Defect; user: User; meterUnit: MeterUnit }) {
  const notify = useNotify()
  const key = workKey(user, defect)
  const [draft] = useState(() => {
    const values = { ...empty, ...readDraft<Values>(key) }
    const photos = values.photos.filter(({ sentAt }) => Date.now() - sentAt < photosLast)
    return { values: { ...values, photos }, photosExpired: photos.length < values.photos.length }
  })
  const form = useForm<Values>({ defaultValues: draft.values })
  const { register, handleSubmit, control, reset, getValues, setValue, formState: { errors } } = form
  const parts = useFieldArray({ control, name: 'parts' })
  useDraft(form, key, unrecorded)
  const [discarding, setDiscarding] = useState(false)
  const hasNotes = !!useWatch({ control, compute: unrecorded })
  const photos = useWatch({ control, name: 'photos' })
  // Where the keyboard goes when the button that it was on is removed.
  const addPart = useRef<HTMLButtonElement>(null)
  const addPhotos = useRef<HTMLInputElement>(null)

  const save = useChange(
    defect.id,
    (work: Values) => recordDefectWork(defect.id, {
      revision: work.revision!,
      description: work.description,
      parts: work.parts.map(({ name, quantity }) => ({ name, quantity: Number(quantity) })),
      labor_hours: optionalNumber(work.hours),
      meter_reading: optionalNumber(work.meter),
      photo_ids: work.photos.map(({ id }) => id),
    }),
    () => {
      deleteDraft(key)
      reset(empty)
      notify({ tone: 'success', text: t('defect.recorded') })
    },
  )
  const send = useMutation({
    mutationFn: async (files: File[]) => {
      // One at a time, because a phone may not have the memory for several large pictures.
      const failures: unknown[] = []
      for (const file of files) {
        try {
          const id = await sendPhoto(file)
          setValue('photos', [...getValues('photos'), { id, sentAt: Date.now() }])
        } catch (error) {
          failures.push(error) // the others can still work
        }
      }
      if (failures.length > 0) throw failures[0]
    },
  })

  const record = (work: Values) => {
    const revision = work.revision ?? defect.revision
    setValue('revision', revision)
    save.mutate({ ...work, revision }, { onError: (error) => { if (!mayHaveWorked(error)) setValue('revision', null) } })
  }
  // While the notes are on their way, nothing can be added that would be cleared with them.
  const saving = save.isPending
  const busy = saving || send.isPending
  const removePart = (index: number) => {
    if (saving) return
    parts.remove(index)
    addPart.current?.focus()
  }
  const removePhoto = (id: string) => {
    if (busy) return
    setValue('photos', getValues('photos').filter((photo) => photo.id !== id))
    addPhotos.current?.focus()
  }

  return (
    <section>
      <LeaveGuard unsaved={send.isPending} />
      <h2>{t('defect.work')}</h2>
      <div className="card narrow">
        <p className="hint">{t('defect.work_hint')} {t('defect.draft_hint')}</p>
        <Form
          submit={t('defect.record')} busy={busy} error={save.error}
          onSubmit={handleSubmit(record)}
          actions={hasNotes && <button type="button" aria-disabled={busy} onClick={() => { if (!busy) setDiscarding(true) }}>{t('defect.discard')}</button>}
        >
          <TextAreaField
            label={t('defect.description')} hint={t('defect.description_hint')} maxLength={2000} readOnly={saving} error={errors.description?.message}
            {...register('description', { validate: isFilled })}
          />
          <fieldset className="parts">
            <legend>{t('defect.parts')}</legend>
            {parts.fields.map((field, i) => (
              <div className="part" key={field.id}>
                <TextField
                  label={t('defect.part', { number: i + 1 })} maxLength={200} autoComplete="off" readOnly={saving} error={errors.parts?.[i]?.name?.message}
                  {...register(`parts.${i}.name`, { validate: isFilled })}
                />
                <TextField
                  label={t('defect.quantity')} inputMode="decimal" readOnly={saving} autoComplete="off" error={errors.parts?.[i]?.quantity?.message}
                  {...register(`parts.${i}.quantity`, { validate: isQuantity })}
                />
                <button type="button" aria-disabled={saving} onClick={() => removePart(i)}>{t('defect.remove_part', { number: i + 1 })}</button>
              </div>
            ))}
            {parts.fields.length < mostParts && (
              <button type="button" ref={addPart} aria-disabled={saving} onClick={() => { if (!saving) parts.append({ name: '', quantity: '1' }) }}>{t('defect.add_part')}</button>
            )}
          </fieldset>
          <TextField
            label={t('defect.labor')} hint={t('defect.labor_hint')} inputMode="decimal" readOnly={saving} autoComplete="off" error={errors.hours?.message}
            {...register('hours', { validate: numberUpTo(mostHours) })}
          />
          <TextField
            label={t('defect.meter')} hint={t(`defect.meter_hint.${meterUnit}`)} inputMode="decimal" readOnly={saving} autoComplete="off" error={errors.meter?.message}
            {...register('meter', { validate: numberUpTo(mostMeter) })}
          />
          <TextField
            label={t('defect.photos')} hint={t('defect.photos_hint')} type="file" accept="image/*" multiple ref={addPhotos}
            error={send.error ? errorText(send.error) : undefined} aria-disabled={busy}
            onClick={(event) => { if (busy) event.preventDefault() }}
            onChange={(event) => {
              const files = [...(event.target.files ?? [])]
              event.target.value = '' // so that the same file can be chosen again
              if (files.length > 0) send.mutate(files)
            }}
          />
          {/* Always present, because screen readers announce only what is added to it. */}
          <output>{send.isPending && t('defect.photos_sending', { count: send.variables.length })}</output>
          {draft.photosExpired && photos.length === 0 && <p className="note warning">{t('defect.photos_expired')}</p>}
          {photos.length > 0 && (
            <ul className="photos">
              {photos.map(({ id }, i) => (
                <li key={id}>
                  <Photo id={id} name={t('defect.photo_added', { number: i + 1 })} />
                  <button type="button" aria-disabled={busy} onClick={() => removePhoto(id)}>{t('defect.remove_photo', { number: i + 1 })}</button>
                </li>
              ))}
            </ul>
          )}
        </Form>
      </div>
      {discarding && (
        <Dialog title={t('defect.discard_title')} onClose={() => setDiscarding(false)}>
          <div className="stack">
            <p>{t('defect.discard_text')}</p>
            <div className="buttons">
              <button type="button" className="primary" onClick={() => setDiscarding(false)}>{t('defect.discard_no')}</button>
              <button type="button" onClick={() => { reset(empty); save.reset(); setDiscarding(false) }}>{t('defect.discard_yes')}</button>
            </div>
          </div>
        </Dialog>
      )}
    </section>
  )
}
