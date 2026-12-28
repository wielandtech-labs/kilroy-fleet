// SPDX-License-Identifier: AGPL-3.0-or-later
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

/** All that someone who is only a driver sees. */
export default function UseTheApp() {
  return <Page title={t('driver.title')}><p>{t('driver.text')}</p></Page>
}
