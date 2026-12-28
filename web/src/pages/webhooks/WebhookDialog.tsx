// SPDX-License-Identifier: AGPL-3.0-or-later
import { useForm } from 'react-hook-form'
import { createWebhook, EventType, updateWebhook, type NewWebhook, type Webhook } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { CheckboxGroup, Form, TextField } from '../../components/Form.tsx'
import { useSave } from '../../save.ts'
import { t } from '../../text/index.ts'
import { eventName, webhooksKey } from './webhooks.ts'

interface Props {
  /** The webhook to edit. Leave it out to add one. */
  webhook?: Webhook
  onClose: () => void
  /** Called after every save, with the secret of a new webhook. */
  onSaved: (secret?: string) => void
}

export default function WebhookDialog({ webhook, onClose, onSaved }: Props) {
  const { register, handleSubmit, formState: { errors } } = useForm<NewWebhook>({
    defaultValues: { url: webhook?.url, event_types: webhook?.event_types ?? [] },
  })
  const save = useSave({
    save: async (values: NewWebhook) => {
      if (!webhook) return (await call(createWebhook(values))).secret
      await call(updateWebhook(webhook.id, values))
    },
    refresh: webhooksKey,
    onSaved,
    isSecret: !webhook,
  })
  return (
    <Dialog title={t(webhook ? 'webhooks.edit_title' : 'webhooks.add')} onClose={onClose}>
      <Form
        submit={t('form.save')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField
          label={t('webhooks.url')} hint={t('webhooks.url_hint')} type="url" maxLength={2000} autoComplete="off" error={errors.url?.message}
          {...register('url', { validate: (url) => /^https?:\/\/\S+$/.test(url.trim()) || t('webhooks.url_invalid'), setValueAs: (url?: string) => url?.trim() ?? '' })}
        />
        <CheckboxGroup
          label={t('webhooks.events')} options={Object.values(EventType).map((value) => ({ value, label: eventName(value) }))}
          error={errors.event_types?.message} {...register('event_types', { required: t('form.choose_some') })}
        />
      </Form>
    </Dialog>
  )
}
