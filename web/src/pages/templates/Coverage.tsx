// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { FmcsaItem } from '../../api/client.gen.ts'
import Dialog from '../../components/Dialog.tsx'
import { Form, isFilled, TextField } from '../../components/Form.tsx'
import { t } from '../../text/index.ts'
import { uncoveredItems, type Content } from './content.ts'

export interface EditProps {
  content: Content
  /** Whether the template is checked against the FMCSA items. */
  checked: boolean
  onChange: (change: (content: Content) => Content) => void
  /** Called when a form opens or closes. */
  onFormOpen: (open: boolean) => void
}

/** Names the FMCSA items that nothing covers yet, and lets the admin say that one does not apply. */
export default function Coverage({ content, checked, onChange, onFormOpen }: EditProps) {
  const [marking, setMarking] = useState<FmcsaItem | null>(null)
  const open = (item: FmcsaItem | null) => { setMarking(item); onFormOpen(item !== null) }
  if (!checked) {
    return (
      <section>
        <h2>{t('coverage.title')}</h2>
        <p>{t('coverage.unchecked')}</p>
      </section>
    )
  }
  const uncovered = uncoveredItems(content)
  const total = Object.keys(FmcsaItem).length
  const marked = content.not_applicable_items
  return (
    <section>
      <h2>{t('coverage.title')}</h2>
      <output className={uncovered.length > 0 ? 'note warning' : 'note'}>
        {uncovered.length > 0 ? t('coverage.uncovered', { count: uncovered.length, total }) : t('coverage.complete', { total })}
      </output>
      <ul className="items">
        {uncovered.map((item) => {
          const label = t(`fmcsa_item.${item}`)
          return (
            <li key={item}>
              <p><strong>{label}</strong></p>
              <button type="button" aria-label={t('coverage.mark_named', { item: label })} onClick={() => open(item)}>{t('coverage.mark')}</button>
            </li>
          )
        })}
      </ul>
      {marked.length > 0 && (
        <>
          <h3>{t('coverage.not_applicable')}</h3>
          <ul className="items">
            {marked.map(({ item, reason }) => {
              const label = t(`fmcsa_item.${item}`)
              return (
                <li key={item}>
                  <p><strong>{label}</strong> {reason}</p>
                  <button
                    type="button" aria-label={t('coverage.unmark_named', { item: label })}
                    onClick={() => onChange((now) => ({ ...now, not_applicable_items: now.not_applicable_items.filter((other) => other.item !== item) }))}
                  >
                    {t('coverage.unmark')}
                  </button>
                </li>
              )
            })}
          </ul>
        </>
      )}
      {marking && (
        <ReasonDialog
          item={marking} onClose={() => open(null)}
          onSave={(reason) => {
            onChange((now) => ({ ...now, not_applicable_items: [...now.not_applicable_items, { item: marking, reason }] }))
            open(null)
          }}
        />
      )}
    </section>
  )
}

function ReasonDialog({ item, onSave, onClose }: { item: FmcsaItem; onSave: (reason: string) => void; onClose: () => void }) {
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { reason: '' } })
  return (
    <Dialog title={t('coverage.mark_named', { item: t(`fmcsa_item.${item}`) })} onClose={onClose}>
      <Form
        submit={t('coverage.mark')} busy={false} onSubmit={handleSubmit(({ reason }) => onSave(reason.trim()))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('coverage.reason')} hint={t('coverage.reason_hint')} maxLength={200} error={errors.reason?.message} {...register('reason', { validate: isFilled })} />
      </Form>
    </Dialog>
  )
}
