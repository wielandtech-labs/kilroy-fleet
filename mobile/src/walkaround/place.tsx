// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { createContext, use, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import type { FleetDatabase } from '../fleet/database'
import { useFleet } from '../fleet/context'
import { useSession } from '../session/context'

/** A screen above the home screen. Its parameters are only IDs, a step, and what was searched for. */
interface OpenScreen {
  name: string
  params?: Record<string, string>
}

export async function savePlace({ db }: FleetDatabase, user: string, screens: OpenScreen[]): Promise<void> {
  await db.runAsync(
    'INSERT INTO places (user_id, screens) VALUES (?, ?) ON CONFLICT (user_id) DO UPDATE SET screens = excluded.screens',
    user,
    JSON.stringify(screens),
  )
}

export async function loadPlace({ db }: FleetDatabase, user: string): Promise<OpenScreen[]> {
  const row = await db.getFirstAsync<{ screens: string }>('SELECT screens FROM places WHERE user_id = ?', user)
  return row === null ? [] : (JSON.parse(row.screens) as OpenScreen[])
}

/** Whose screens are saved, and the names of those that are still being opened again. */
interface Restored {
  user: string
  opening: string[]
}

/** Null until the saved screens were read. Until then, the current ones must not replace them. */
const PlaceContext = createContext<RefObject<Restored | null> | null>(null)

/** Remembers the screens that a driver has open, so that they are there after the app was closed. */
export function PlaceProvider({ children }: { children: ReactNode }) {
  return <PlaceContext value={useRef<Restored | null>(null)}>{children}</PlaceContext>
}

/**
 * Screens that are not opened again. Only admins see these. Assigning tags needs the server's latest data, and the admin
 * role may be gone. Opening a screen that is not allowed leads back to the home screen, which would
 * then open it again without end.
 */
const notSaved = ['home', 'tag-pick', 'tag-vehicle', 'tag-zone', 'set-up-pins']

interface NavigationState {
  routes: { name: string; params?: object }[]
}

/** Gives a function that saves the open screens. Call it whenever they change. */
export function useSavePlace(): (state: NavigationState | undefined) => void {
  const placeRef = use(PlaceContext)!
  const { fleet } = useFleet()
  return (state) => {
    if (placeRef.current === null || state?.routes[0]?.name !== 'home') return
    const { user, opening } = placeRef.current
    // The router can report the home screen once more before it opens the saved screens above it. If that
    // replaced them and the phone stopped the app right then, the driver's place would be lost.
    const above = state.routes.slice(1)
    if (above.length < opening.length && above.every(({ name }, index) => name === opening[index])) return
    placeRef.current = { user, opening: [] }
    const kept = state.routes.filter(({ name }) => !notSaved.includes(name))
    const screens = kept.map(({ name, params }) => ({ name, params: params as OpenScreen['params'] }))
    // Losing the place is not worth an error message: the answers are saved by themselves.
    void fleet.write((database) => savePlace(database, user, screens), { silent: true }).catch(() => {})
  }
}

/** For the home screen: opens the saved screens again above it. Returns whether that is done. */
export function useRestorePlace(): boolean {
  const placeRef = use(PlaceContext)!
  const { fleet } = useFleet()
  const { state } = useSession()
  const router = useRouter()
  const user = state.account?.user.id
  const [done, setDone] = useState(false)
  useEffect(() => {
    if (user === undefined) return
    let wanted = true
    const open = (screens: OpenScreen[]) => {
      if (!wanted) return
      placeRef.current = { user, opening: screens.map(({ name }) => name) }
      for (const { name, params } of screens) router.push({ pathname: `/${name}`, params } as Parameters<typeof router.push>[0])
      setDone(true)
    }
    void fleet.read((database) => loadPlace(database, user)).then((screens) => open(screens ?? []), () => open([]))
    return () => {
      wanted = false
      placeRef.current = null
    }
  }, [fleet, placeRef, router, user])
  return done
}
