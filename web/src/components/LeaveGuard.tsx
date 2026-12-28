// SPDX-License-Identifier: AGPL-3.0-or-later
import { useEffect } from 'react'
import { useBlocker } from 'react-router'
import { t } from '../text/index.ts'
import Dialog from './Dialog.tsx'

/** Asks before the user leaves a screen that has unsaved changes, by any link, by going back, by signing out or by closing the tab. */
export default function LeaveGuard({ unsaved }: { unsaved: boolean }) {
  const blocker = useBlocker(({ currentLocation, nextLocation }) => unsaved && currentLocation.pathname !== nextLocation.pathname)
  useEffect(() => {
    if (!unsaved) return
    const ask = (event: BeforeUnloadEvent) => event.preventDefault() // the browser shows its own question
    window.addEventListener('beforeunload', ask)
    return () => window.removeEventListener('beforeunload', ask)
  }, [unsaved])

  if (blocker.state !== 'blocked') return null
  const stay = () => blocker.reset()
  return (
    <Dialog title={t('leave.title')} onClose={stay}>
      <div className="stack">
        <p>{t('leave.text')}</p>
        <div className="buttons">
          <button type="button" className="primary" onClick={stay}>{t('leave.stay')}</button>
          <button type="button" onClick={() => blocker.proceed()}>{t('leave.leave')}</button>
        </div>
      </div>
    </Dialog>
  )
}
