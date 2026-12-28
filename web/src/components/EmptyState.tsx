// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'

interface Props {
  title: string
  children?: ReactNode
  /** What the user can do about it, such as a button that adds the first record. */
  action?: ReactNode
}

/** Says that there is nothing to show, and why. */
export default function EmptyState({ title, children, action }: Props) {
  return (
    <div className="empty">
      <p className="empty-title">{title}</p>
      {children && <p>{children}</p>}
      {action}
    </div>
  )
}
