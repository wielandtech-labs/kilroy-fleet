// SPDX-License-Identifier: Apache-2.0
import { createContext, use, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { AppState } from 'react-native'
import { useSession } from '../session/context'
import { Fleet, type FleetState } from './fleet'

const FleetContext = createContext<Fleet | null>(null)

/** Keeps the fleet on the phone up to date while the app is on the screen. */
export function FleetProvider({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const [fleet] = useState(() => new Fleet(session))

  useEffect(() => {
    const stop = fleet.start()
    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') void fleet.sync()
    })
    return () => {
      subscription.remove()
      stop()
    }
  }, [fleet])

  return <FleetContext value={fleet}>{children}</FleetContext>
}

export function useFleet(): { fleet: Fleet; state: FleetState } {
  const fleet = use(FleetContext)
  if (fleet === null) throw new Error('useFleet needs a FleetProvider')
  return { fleet, state: useSyncExternalStore(fleet.subscribe, fleet.getState) }
}
