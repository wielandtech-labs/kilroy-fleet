// SPDX-License-Identifier: Apache-2.0
import { useRef, useState } from 'react'
import { text } from '../text'

/** Runs one task at a time for a screen, and holds the message to show if it failed. */
export function useTask(describe: (error: unknown) => string = () => text('something_wrong')) {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const running = useRef(false)

  const run = async (task: () => Promise<string | null | void>) => {
    // The state is too late to stop a second press in the same moment.
    if (running.current) return
    running.current = true
    setBusy(true)
    setProblem(null)
    try {
      setProblem((await task()) ?? null)
    } catch (error) {
      setProblem(describe(error))
    } finally {
      running.current = false
      setBusy(false)
    }
  }

  return { busy, problem, run }
}
