// SPDX-License-Identifier: AGPL-3.0-or-later
import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { t } from '../text/index.ts'

interface Props {
  title: string
  /** Called when the user closes the dialog. Stop rendering it then. */
  onClose: () => void
  children: ReactNode
}

/**
 * Asks something before the user goes on. Render it only while it is open. The browser keeps
 * the keyboard inside, closes it on Escape, and returns the focus afterwards.
 */
export default function Dialog({ title, onClose, children }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  // A layout effect, because the focus returns only if close() runs before React removes this.
  useLayoutEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])
  return (
    <dialog ref={dialog} aria-labelledby={titleId} onCancel={(event) => { event.preventDefault(); onClose() }}>
      <div className="dialog-head">
        <h2 id={titleId}>{title}</h2>
        <button type="button" onClick={onClose}>{t('dialog.close')}</button>
      </div>
      {children}
    </dialog>
  )
}
