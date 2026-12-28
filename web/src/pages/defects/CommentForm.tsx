// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { commentOnDefect, type Defect, type User } from '../../api/client.gen.ts'
import { mayHaveWorked } from '../../api/errors.ts'
import { Form, isFilled, TextAreaField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { deleteDraft, draftKey, readDraft, useDraft } from '../../drafts.ts'
import { t } from '../../text/index.ts'
import { useChange } from './defects.ts'

interface Values {
  text: string
  /** The defect's revision when this was sent, until the server says no, as in WorkForm. */
  revision: number | null
}

const empty: Values = { text: '', revision: null }
const unsent = (values: Values) => (values.text ? values : null)

/** Adds a comment, whatever the defect's status. What is typed survives closing the page. Give it a key per defect. */
export default function CommentForm({ defect, user }: { defect: Defect; user: User }) {
  const notify = useNotify()
  const key = draftKey('comment', user.id, defect.id)
  const [saved] = useState(() => readDraft<Values>(key))
  const form = useForm<Values>({ defaultValues: { ...empty, ...saved } })
  const { register, handleSubmit, reset, setValue, formState: { errors } } = form
  useDraft(form, key, unsent)

  const save = useChange(
    defect.id,
    ({ text, revision }: Values) => commentOnDefect(defect.id, { revision: revision!, text }),
    () => {
      deleteDraft(key)
      reset(empty)
      notify({ tone: 'success', text: t('defect.commented') })
    },
  )
  const send = (values: Values) => {
    const revision = values.revision ?? defect.revision
    setValue('revision', revision)
    save.mutate({ ...values, revision }, { onError: (error) => { if (!mayHaveWorked(error)) setValue('revision', null) } })
  }

  return (
    <section>
      <h2>{t('defect.comment_title')}</h2>
      <div className="card narrow">
        <Form submit={t('defect.comment_send')} busy={save.isPending} error={save.error} onSubmit={handleSubmit(send)}>
          <TextAreaField
            label={t('defect.comment')} hint={t('defect.comment_hint')} maxLength={2000} readOnly={save.isPending} error={errors.text?.message}
            {...register('text', { validate: isFilled })}
          />
        </Form>
      </div>
    </section>
  )
}
