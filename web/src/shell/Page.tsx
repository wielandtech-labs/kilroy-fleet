// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import { t } from '../text/index.ts'

interface Props {
  title: string
  /** Buttons or links beside the title. */
  actions?: ReactNode
  children?: ReactNode
}

/** The content of a screen, with its heading and the title of the browser tab. */
export default function Page({ title, actions, children }: Props) {
  return (
    <>
      <title>{t('page_title', { page: title })}</title>
      <div className="page-head">
        <h1>{title}</h1>
        {actions}
      </div>
      {children}
    </>
  )
}
