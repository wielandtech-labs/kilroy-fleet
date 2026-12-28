// SPDX-License-Identifier: AGPL-3.0-or-later
import { useParams } from 'react-router'
import { listWebhookDeliveries, type Webhook, type WebhookAttempt } from '../../api/client.gen.ts'
import { call, errorText } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useList } from '../../components/Table.tsx'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import { eventName, eventNames, useWebhooks, webhooksKey } from './webhooks.ts'

/** One webhook, and what was sent to it. */
export default function WebhookPage() {
  const { webhookId } = useParams()
  const webhooks = useWebhooks() // the server has no way to read one
  const webhook = webhooks.data?.find(({ id }) => id === webhookId)
  if (webhook) {
    return (
      <Page title={t('webhooks.one')}>
        <div className="card">
          <dl className="details">
            <div className="wide"><dt>{t('webhooks.url')}</dt><dd>{webhook.url}</dd></div>
            <div className="wide"><dt>{t('webhooks.events')}</dt><dd>{eventNames(webhook.event_types)}</dd></div>
            <div><dt>{t('webhooks.created')}</dt><dd>{dateTime(webhook.created_at)}</dd></div>
          </dl>
        </div>
        <Deliveries webhook={webhook} />
      </Page>
    )
  }
  if (webhooks.data) return <NotFound />
  return (
    <Page title={t('webhooks.one')}>
      {webhooks.error ? (
        <>
          <p role="alert">{errorText(webhooks.error)}</p>
          <button type="button" onClick={() => void webhooks.refetch()}>{t('try_again')}</button>
        </>
      ) : <output>{t('loading')}</output>}
    </Page>
  )
}

function Deliveries({ webhook }: { webhook: Webhook }) {
  const list = useList([...webhooksKey, webhook.id, 'deliveries'], (cursor) => call(listWebhookDeliveries(webhook.id, { cursor })))
  return (
    <section>
      <div className="page-head">
        <h2>{t('deliveries.title')}</h2>
        <button type="button" onClick={list.retry}>{t('deliveries.refresh')}</button>
      </div>
      <p className="hint table-hint">{t('deliveries.text')}</p>
      <Table
        caption={t('deliveries.title')} list={list} empty={<EmptyState title={t('deliveries.empty')}>{t('deliveries.empty_text')}</EmptyState>}
        columns={[
          { header: t('deliveries.event'), cell: (delivery) => eventName(delivery.event_type) },
          { header: t('deliveries.at'), cell: (delivery) => dateTime(delivery.event_at) },
          { header: t('deliveries.status'), cell: (delivery) => <StatusBadge kind="delivery" value={delivery.status} /> },
          {
            header: t('deliveries.tries'),
            cell: ({ attempts }) => attempts.length > 0 && <ul>{attempts.map((attempt) => <li key={attempt.number}>{attemptText(attempt)}</li>)}</ul>,
          },
          { header: t('deliveries.event_id'), cell: (delivery) => <code>{delivery.event_id}</code> },
        ]}
      />
    </section>
  )
}

function attemptText({ at, error, response_status: status }: WebhookAttempt): string {
  const time = dateTime(at)
  if (status) return t('deliveries.answered', { time, status })
  return t('deliveries.not_answered', { time, reason: t(`webhook_error.${error ?? 'connection_failed'}`) })
}
