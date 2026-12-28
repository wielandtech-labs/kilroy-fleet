// SPDX-License-Identifier: Apache-2.0
import { useFocusEffect } from 'expo-router'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTask } from '../components/useTask'
import { useSession } from '../session/context'
import { describeProblem, loadTaggedVehicle, type TaggedVehicle } from './tagging'

/** Asks the server for a vehicle and its tags, each time that the screen comes to the front. */
export function useTaggedVehicle(id: string) {
  const { session } = useSession()
  const [vehicle, setVehicle] = useState<TaggedVehicle>()
  const { problem, run } = useTask(describeProblem)
  const load = () => run(async () => setVehicle(await loadTaggedVehicle(session, id)))
  const latest = useRef(load)
  useEffect(() => {
    latest.current = load
  })
  useFocusEffect(useCallback(() => void latest.current(), []))
  return { vehicle, setVehicle, problem, load }
}
