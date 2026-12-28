// SPDX-License-Identifier: AGPL-3.0-or-later
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { t } from '../text/index.ts'

const showFor = 10_000 // milliseconds
const most = 3

interface Notification {
  /** Success messages go away by themselves. Errors stay until dismissed. */
  tone: 'success' | 'error'
  text: string
}

const NotifyContext = createContext<(notification: Notification) => void>(() => {})

/** Returns a function that shows a short message, which stays when the user changes screens. */
export function useNotify() {
  return useContext(NotifyContext)
}

export function NotificationsProvider({ children }: { children: ReactNode }) {
  const [shown, setShown] = useState<(Notification & { id: number })[]>([])
  const lastId = useRef(0)
  const notify = useCallback((notification: Notification) => {
    const id = ++lastId.current
    setShown((before) => [...before, { ...notification, id }].slice(-most))
  }, [])
  const dismiss = useCallback((id: number) => setShown((before) => before.filter((n) => n.id !== id)), [])
  return (
    <NotifyContext value={notify}>
      {children}
      {/* Always present, because screen readers announce only what is added to it. */}
      <section className="notifications" aria-label={t('notifications.label')} aria-live="polite">
        {shown.map((n) => <Item key={n.id} {...n} onDismiss={() => dismiss(n.id)} />)}
      </section>
    </NotifyContext>
  )
}

function Item({ tone, text, onDismiss }: Notification & { onDismiss: () => void }) {
  const [paused, setPaused] = useState(false)
  const dismiss = useRef(onDismiss)
  useEffect(() => { dismiss.current = onDismiss })
  useEffect(() => {
    if (tone === 'error' || paused) return
    const timer = setTimeout(() => dismiss.current(), showFor)
    return () => clearTimeout(timer)
  }, [tone, paused])
  return (
    <div
      className={`notification ${tone}`}
      onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}
    >
      <p>{text}</p>
      <button type="button" onClick={onDismiss}>{t('notifications.dismiss')}</button>
    </div>
  )
}
