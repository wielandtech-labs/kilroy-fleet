// SPDX-License-Identifier: AGPL-3.0-or-later
import { Link } from 'react-router'
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

export function NotFound() {
  return (
    <Page title={t('not_found.title')}>
      <p>{t('not_found.text')}</p>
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
