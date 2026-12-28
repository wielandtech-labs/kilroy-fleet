// SPDX-License-Identifier: Apache-2.0
import { createContext, use, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { AppState } from 'react-native'
import { Session, type State } from './session'

const SessionContext = createContext<Session | null>(null)

const checkIntervalMs = 30_000

/** Loads the session, and checks the server while the app is on the screen. */
export function SessionProvider({ children }: { children: ReactNode }) {
  const [session] = useState(() => new Session())

  useEffect(() => {
    let timer: ReturnType<typeof setInterval> | undefined
    const pause = () => clearInterval(timer)
    const resume = () => {
      pause()
      void session.resume()
      timer = setInterval(() => void session.check(), checkIntervalMs)
    }
    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') resume()
      else if (state === 'background') pause()
    })
    void session.load().then(resume)
    return () => {
      subscription.remove()
      pause()
    }
  }, [session])

  return <SessionContext value={session}>{children}</SessionContext>
}

export function useSession(): { session: Session; state: State } {
  const session = use(SessionContext)
  if (session === null) throw new Error('useSession needs a SessionProvider')
  return { session, state: useSyncExternalStore(session.subscribe, session.getState) }
}
