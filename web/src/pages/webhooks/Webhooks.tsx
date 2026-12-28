// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { Link } from 'react-router'
import { deleteWebhook, type Webhook } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import CopyField from '../../components/CopyField.tsx'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { useSave } from '../../save.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import WebhookDialog from './WebhookDialog.tsx'
import { eventNames, useWebhooks, webhooksKey } from './webhooks.ts'

type Open = { dialog: 'add' } | { dialog: 'edit' | 'delete'; webhook: Webhook }

export default function Webhooks() {
  const notify = useNotify()
  const [open, setOpen] = useState<Open | null>(null)
  const [secret, setSecret] = useState<string>()
  const list = useLocalList(useWebhooks(), {}, () => true)
  return (
    <Page
      title={t('webhooks.title')}
      actions={<button type="button" className="primary" onClick={() => setOpen({ dialog: 'add' })}>{t('webhooks.add')}</button>}
    >
      <p className="hint table-hint">{t('webhooks.text')}</p>
      <Table
        caption={t('webhooks.title')} list={list} empty={<EmptyState title={t('webhooks.empty')}>{t('webhooks.empty_text')}</EmptyState>}
        columns={[
          { header: t('webhooks.url'), cell: ({ id, url }) => <Link className="long" to={`/webhooks/${id}`}>{url}</Link> },
          { header: t('webhooks.events'), cell: ({ event_types: types }) => <div className="long">{eventNames(types)}</div> },
          { header: t('webhooks.created'), cell: (webhook) => dateTime(webhook.created_at) },
          {
            header: t('table.actions'),
            cell: (webhook) => (
              <div className="buttons">
                <button type="button" aria-label={t('webhooks.edit_named', { url: webhook.url })} onClick={() => setOpen({ dialog: 'edit', webhook })}>{t('webhooks.edit')}</button>
                <button type="button" aria-label={t('webhooks.delete_named', { url: webhook.url })} onClick={() => setOpen({ dialog: 'delete', webhook })}>{t('webhooks.delete')}</button>
              </div>
            ),
          },
        ]}
      />
      {(open?.dialog === 'add' || open?.dialog === 'edit') && (
        <WebhookDialog
          webhook={open.dialog === 'edit' ? open.webhook : undefined} onClose={() => setOpen(null)}
          onSaved={(created) => {
            notify({ tone: 'success', text: t('webhooks.saved') })
            if (created) setSecret(created)
          }}
        />
      )}
      {open?.dialog === 'delete' && <DeleteDialog webhook={open.webhook} onClose={() => setOpen(null)} />}
      {secret && !open && (
        <Dialog title={t('webhooks.secret_title')} onClose={() => setSecret(undefined)}>
          <div className="stack">
            <p>{t('webhooks.secret_text')}</p>
            <CopyField label={t('webhooks.secret')} value={secret} action={t('webhooks.secret_copy')} copied={t('webhooks.secret_copied')} />
          </div>
        </Dialog>
      )}
    </Page>
  )
}

function DeleteDialog({ webhook, onClose }: { webhook: Webhook; onClose: () => void }) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(deleteWebhook(webhook.id)),
    refresh: webhooksKey,
    onSaved: () => notify({ tone: 'success', text: t('webhooks.deleted') }),
  })
  return (
    <Confirm
      title={t('webhooks.delete_title')} text={t('webhooks.delete_text', { url: webhook.url })}
      action={t('webhooks.delete')} save={save} onClose={onClose}
    />
  )
}
