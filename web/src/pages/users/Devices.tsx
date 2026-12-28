// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { listDevices, revokeDevice, type Device, type User } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useList } from '../../components/Table.tsx'
import { useSave } from '../../save.ts'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

const devicesKey = (user: User) => ['devices', user.id, user.active] // deactivating ends them all

export default function Devices({ user }: { user: User }) {
  const [revoking, setRevoking] = useState<Device | null>(null)
  const list = useList(devicesKey(user), (cursor) => call(listDevices({ user_id: user.id, cursor })))
  return (
    <section>
      <h2>{t('devices.title')}</h2>
      <Table
        caption={t('devices.title')} list={list}
        empty={<EmptyState title={t('devices.empty')}>{t('devices.empty_text', { name: user.name })}</EmptyState>}
        columns={[
          {
            header: t('devices.device'),
            cell: (device) => <>{deviceName(device)}{device.current && <> <span className="badge info">{t('devices.current')}</span></>}</>,
          },
          { header: t('devices.kind'), cell: (device) => t(`devices.${device.kind}`) },
          { header: t('devices.signed_in'), cell: (device) => dateTime(device.signed_in_at) },
          { header: t('devices.last_seen'), cell: (device) => dateTime(device.last_seen_at) },
          {
            header: t('table.actions'),
            cell: (device) => (
              <button type="button" aria-label={t('devices.revoke_named', { device: deviceName(device) })} onClick={() => setRevoking(device)}>
                {t('devices.revoke')}
              </button>
            ),
          },
        ]}
      />
      {revoking && <RevokeDialog user={user} device={revoking} onClose={() => setRevoking(null)} />}
    </section>
  )
}

function RevokeDialog({ user, device, onClose }: { user: User; device: Device; onClose: () => void }) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(revokeDevice(device.id)),
    refresh: devicesKey(user),
    onSaved: () => notify({ tone: 'success', text: t('devices.revoked') }),
  })
  return (
    <Confirm
      title={t('devices.revoke_named', { device: deviceName(device) })} text={t('devices.revoke_text', { name: user.name })}
      action={t('devices.revoke')} save={save} onClose={onClose}
    />
  )
}

// The first match counts, because most browsers also name the ones they descend from.
const browsers = [['Edg', 'Edge'], ['OPR/', 'Opera'], ['Firefox/', 'Firefox'], ['Chrome/', 'Chrome'], ['CriOS/', 'Chrome'], ['FxiOS/', 'Firefox'], ['Safari/', 'Safari']]
const systems = [['Android', 'Android'], ['iPhone', 'iPhone'], ['iPad', 'iPad'], ['Windows', 'Windows'], ['Mac OS X', 'Mac'], ['CrOS', 'ChromeOS'], ['Linux', 'Linux']]

/** The phone's own name, or a short form of what a browser says about itself. */
export function deviceName({ kind, name }: Pick<Device, 'kind' | 'name'>): string {
  if (kind === 'browser') {
    const find = (known: string[][]) => known.find(([mark]) => name.includes(mark))?.[1]
    const [browser, system] = [find(browsers), find(systems)]
    if (browser && system) return t('devices.browser_on', { browser, system })
  }
  return name || t('devices.unknown')
}
