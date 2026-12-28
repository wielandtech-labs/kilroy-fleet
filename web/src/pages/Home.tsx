// SPDX-License-Identifier: AGPL-3.0-or-later
import EmptyState from '../components/EmptyState.tsx'
import { useSession } from '../session.ts'
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

export default function Home() {
  const { data: user } = useSession()
  return (
    <Page title={t('home.title', { name: user?.name })}>
      <EmptyState title={t('home.empty')}>{t('home.empty_text')}</EmptyState>
    </Page>
  )
}
