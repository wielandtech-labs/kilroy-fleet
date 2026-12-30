// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { previewRetention, saveRetention, type RetentionChange } from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, RadioGroup, TextField } from '../../components/Form.tsx'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import { useSave } from '../../save.ts'
import { t } from '../../text/index.ts'
import Counts, { isNone } from './Counts.tsx'
import { retentionKey } from './retention.ts'

const min = 4
const max = 600

interface Values {
  keep: 'all' | 'some'
  months: string
}

const toValues = (months: number | null): Values => ({ keep: months === null ? 'all' : 'some', months: months === null ? '' : String(months) })

/** The setting. Keeping records for a shorter time asks again, with the number of records that go. */
export default function Period({ saved }: { saved: number | null }) {
  const [shorter, setShorter] = useState<number | null>(null)
  const { register, handleSubmit, reset, control, formState: { errors, isDirty } } = useForm<Values>({ defaultValues: toValues(saved) })
  const keep = useWatch({ control, name: 'keep' })
  const save = useSaveRetention()
  const submit = handleSubmit((values) => {
    const months = values.keep === 'all' ? null : Number(values.months)
    if (months !== null && (saved === null || months < saved)) {
      save.reset()
      setShorter(months)
      return
    }
    save.mutate({ keep_months: months }, {
      onSuccess: (answer) => reset(toValues(answer.keep_months)),
      // Someone else has chosen a longer time since this page read it.
      onError: (error) => { if (hasCode(error, 'removal_not_confirmed')) setShorter(months) },
    })
  })
  return (
    <div className="card settings">
      <Form onSubmit={submit} submit={t('form.save')} busy={save.isPending} error={hasCode(save.error, 'removal_not_confirmed') ? undefined : save.error}>
        <h2>{t('retention.period')}</h2>
        <p className="hint">{t('retention.period_text')}</p>
        <RadioGroup
          label={t('retention.keep')} {...register('keep')}
          options={[{ value: 'all', label: t('retention.keep_all') }, { value: 'some', label: t('retention.keep_some') }]}
        />
        {keep === 'some' && (
          <TextField
            label={t('retention.months')} hint={t('retention.months_hint')} inputMode="numeric" maxLength={3} autoComplete="off" error={errors.months?.message}
            {...register('months', { validate: (value) => (/^\s*\d+\s*$/.test(value) && Number(value) >= min && Number(value) <= max) || t('retention.months_invalid') })}
          />
        )}
      </Form>
      <LeaveGuard unsaved={isDirty} />
      {shorter !== null && (
        <ConfirmShorter months={shorter} onSaved={() => reset(toValues(shorter))} onClose={() => setShorter(null)} />
      )}
    </div>
  )
}

function useSaveRetention() {
  const notify = useNotify()
  return useSave({
    save: (change: RetentionChange) => call(saveRetention(change)),
    refresh: retentionKey,
    onSaved: () => notify({ tone: 'success', text: t('retention.saved') }),
  })
}

function ConfirmShorter({ months, onSaved, onClose }: { months: number; onSaved: () => void; onClose: () => void }) {
  const save = useSaveRetention()
  // Counted when the dialog opens. The server refuses the change if the numbers are different by then.
  const preview = useQuery({
    queryKey: ['retention-preview', months], queryFn: () => call(previewRetention({ keep_months: months })), staleTime: Infinity, gcTime: 0,
  })
  const counts = preview.isError ? undefined : preview.data
  return (
    <Dialog title={t('retention.confirm_title')} onClose={onClose}>
      {counts ? (
        <Form
          submit={isNone(counts) ? t('retention.confirm_nothing') : t('retention.confirm')} busy={save.isPending || preview.isFetching} error={save.error}
          onSubmit={() => save.mutate({ keep_months: months, confirmed: counts }, {
            onSuccess: () => { onSaved(); onClose() },
            onError: (error) => { if (hasCode(error, 'removal_not_confirmed')) void preview.refetch() },
          })}
          actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
        >
          {isNone(counts) ? <p>{t('retention.confirm_none', { count: months })}</p> : (
            <>
              <p>{t('retention.confirm_text', { count: months })}</p>
              <Counts counts={counts} />
              <p>{t('retention.confirm_undo')}</p>
            </>
          )}
        </Form>
      ) : <Pending error={preview.error} retry={preview.refetch} />}
    </Dialog>
  )
}
