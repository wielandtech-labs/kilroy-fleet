// SPDX-License-Identifier: Apache-2.0
import { createContext, use, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import { AppState } from 'react-native'
import { Queue, type QueueState } from '../sending/queue'
import { Reporter } from '../sending/reporter'
import { useSession } from '../session/context'
import { keepOutOfBackups } from './backups'
import type { FleetDatabase } from './database'
import { Fleet, type FleetState } from './fleet'

const FleetContext = createContext<Fleet | null>(null)
const QueueContext = createContext<Queue | null>(null)

/** Keeps the fleet on the phone up to date, and sends signed inspections, while the app is on the screen. */
export function FleetProvider({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const [fleet] = useState(() => new Fleet(session))
  const [queue] = useState(() => new Queue(session, fleet))
  const [reporter] = useState(() => new Reporter(session, fleet))

  useEffect(() => {
    keepOutOfBackups()
    const stopFleet = fleet.start()
    const stopQueue = queue.start()
    const stopReporter = reporter.start()
    const subscription = AppState.addEventListener('change', (state) => {
      if (state !== 'active') return
      void fleet.sync()
      void queue.send()
      reporter.repeat()
    })
    return () => {
      subscription.remove()
      stopReporter()
      stopQueue()
      stopFleet()
    }
  }, [fleet, queue, reporter])

  return (
    <FleetContext value={fleet}>
      <QueueContext value={queue}>{children}</QueueContext>
    </FleetContext>
  )
}

export function useFleet(): { fleet: Fleet; state: FleetState } {
  const fleet = use(FleetContext)
  if (fleet === null) throw new Error('useFleet needs a FleetProvider')
  return { fleet, state: useSyncExternalStore(fleet.subscribe, fleet.getState) }
}

export function useQueue(): { queue: Queue; state: QueueState } {
  const queue = use(QueueContext)
  if (queue === null) throw new Error('useQueue needs a FleetProvider')
  return { queue, state: useSyncExternalStore(queue.subscribe, queue.getState) }
}

/**
 * Reads from the phone's database, and again whenever it changes. Undefined until the first
 * answer. The task may only depend on `key`.
 */
export function useFleetData<T>(key: string, task: (database: FleetDatabase) => Promise<T>): { data?: T | null; failed: boolean } {
  const { fleet, state } = useFleet()
  const [result, setResult] = useState<{ key: string; data?: T | null; failed: boolean }>({ key, failed: false })
  const latest = useRef(task)
  useEffect(() => {
    latest.current = task
  })
  useEffect(() => {
    let wanted = true
    fleet.read((database) => latest.current(database)).then(
      (data) => wanted && setResult({ key, data, failed: false }),
      // What was read before is still worth showing.
      () => wanted && setResult((before) => ({ ...(before.key === key ? before : { key }), failed: true })),
    )
    return () => {
      wanted = false
    }
  }, [fleet, key, state.revision])
  return result.key === key ? result : { failed: false }
}
