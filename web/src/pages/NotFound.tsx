// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

/** Give a text if there is more to say about why the page is not there. */
export function NotFound({ text = t('not_found.text') }: { text?: string }) {
  return (
    <Page title={t('not_found.title')}>
      <p>{text}</p>
      <p><Link to="/">{t('go_home')}</Link></p>
    </Page>
  )
}

export function NoAccess() {
  return (
    <Page title={t('no_access.title')}>
      <p>{t('no_access.text')}</p>
      <p><Link to="/">{t('go_home')}</Link></p>
    </Page>
  )
}
