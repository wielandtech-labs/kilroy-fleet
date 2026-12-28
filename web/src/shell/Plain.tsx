// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import { useOrgName } from '../session.ts'
import { t } from '../text/index.ts'
import Page from './Page.tsx'

/** A page without the header and menu, for people who are not signed in. */
export default function Plain({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="plain">
      <p className="plain-org">{useOrgName() || t('product')}</p>
      <div className="card">
        <Page title={title}>{children}</Page>
      </div>
    </main>
  )
}
