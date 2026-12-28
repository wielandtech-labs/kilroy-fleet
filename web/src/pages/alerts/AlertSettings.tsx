// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { AlertKind, getUserAlerts, setUserAlerts, type Role, type SiteAlerts, type User } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Form } from '../../components/Form.tsx'
import LeaveGuard from '../../components/LeaveGuard.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { siteOptions, useSites } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { hasRole } from '../../session.ts'
import { t } from '../../text/index.ts'

// Who can get which email. The server checks it again.
const readers: Record<AlertKind, Role[]> = {
  safety_defect: ['manager', 'mechanic'],
  hold: ['manager', 'mechanic'],
  missed_inspection: ['manager'],
}

/** The emails that a user with these roles can get. */
export function alertKinds(user: User): AlertKind[] {
  return Object.values(AlertKind).filter((kind) => hasRole(user, readers[kind]))
}

/** The emails that one user gets, with a checkbox for each site and kind. */
export default function AlertSettings({ user }: { user: User }) {
  const notify = useNotify()
  const key = ['alerts', user.id]
  const kinds = alertKinds(user)
  const sites = useSites()
  const saved = useQuery({ queryKey: key, queryFn: () => call(getUserAlerts(user.id)) })
  const [edited, setEdited] = useState<SiteAlerts[] | null>(null)
  const choices = edited ?? saved.data?.sites ?? []
  const chosen = (siteId: string) => choices.find((site) => site.site_id === siteId)?.alerts ?? []

  const save = useSave({
    // Without the kinds that an earlier role left behind, which the server refuses.
    save: () => call(setUserAlerts(user.id, { sites: choices.map((site) => ({ ...site, alerts: site.alerts.filter((kind) => kinds.includes(kind)) })) })),
    refresh: key,
    onSaved: () => notify({ tone: 'success', text: t('alerts.saved') }),
  })
  const toggle = (siteId: string, kind: AlertKind) => {
    if (save.isPending) return // or the answer would undo it
    const now = chosen(siteId)
    const alerts = now.includes(kind) ? now.filter((other) => other !== kind) : [...now, kind]
    setEdited([...choices.filter((site) => site.site_id !== siteId), { site_id: siteId, alerts }])
  }

  // A retired site has no news, but someone may still want to clear what they chose there.
  const rows = sites.data?.filter((site) => site.status === 'active' || saved.data?.sites.some((other) => other.site_id === site.id))
  const list = useLocalList({
    data: saved.data && rows && siteOptions(rows).map(({ value, label }) => ({ id: value, name: label })),
    error: saved.error ?? sites.error,
    refetch: () => {
      for (const query of [saved, sites]) if (query.isError) void query.refetch()
    },
  }, {}, () => true)

  return (
    <>
      {saved.data?.email_configured === false && <p className="note warning">{t('alerts.no_mail_server')}</p>}
      <Form
        submit={t('form.save')} busy={save.isPending || !edited} error={save.error}
        onSubmit={() => save.mutate(undefined, { onSuccess: () => setEdited(null) })}
      >
        <Table
          caption={t('alerts.title')} list={list} empty={<EmptyState title={t('sites.empty')}>{t('sites.empty_text')}</EmptyState>}
          columns={[
            { header: t('alerts.site'), cell: (site) => site.name },
            ...kinds.map((kind) => ({
              header: t(`alert_kind.${kind}`),
              cell: ({ id, name }: { id: string; name: string }) => (
                <label className="tick">
                  <input type="checkbox" checked={chosen(id).includes(kind)} onChange={() => toggle(id, kind)} />
                  <span className="hidden">{t('alerts.kind_at', { kind: t(`alert_kind.${kind}`), site: name })}</span>
                </label>
              ),
            })),
          ]}
        />
      </Form>
      <LeaveGuard unsaved={!!edited} />
    </>
  )
}
