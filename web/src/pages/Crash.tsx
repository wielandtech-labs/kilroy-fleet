// SPDX-License-Identifier: AGPL-3.0-or-later
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

/** Shown in place of a screen that failed because of a bug. */
export default function Crash() {
  return (
    <Page title={t('crash.title')}>
      <p>{t('crash.text')}</p>
      <button type="button" onClick={() => window.location.reload()}>{t('crash.reload')}</button>
    </Page>
  )
}
