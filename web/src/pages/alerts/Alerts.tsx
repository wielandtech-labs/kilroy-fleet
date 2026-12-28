// SPDX-License-Identifier: AGPL-3.0-or-later
import { useSession } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import AlertSettings from './AlertSettings.tsx'

/** Which emails the signed-in user gets. */
export default function Alerts() {
  const { data: user } = useSession()
  return (
    <Page title={t('alerts.title')}>
      <p className="hint table-hint">{t('alerts.text', { email: user?.email })}</p>
      {user && <AlertSettings user={user} />}
    </Page>
  )
}
