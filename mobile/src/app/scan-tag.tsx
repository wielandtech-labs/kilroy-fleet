// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import { useState } from 'react'
import { signal } from '../components/signal'
import { Button, Problem, Screen } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useFleet } from '../fleet/context'
import { text } from '../text'
import { useDriver } from '../walkaround/context'
import { Scanner } from '../walkaround/scanner'
import { findTag, type TagPlace } from '../walkaround/tags'
import { saveStartingScan, type TagReading } from '../walkaround/walkaround'

/** Finds a vehicle by any of its tags. */
export default function ScanTag() {
  const router = useRouter()
  const isOpen = useIsOpen()
  const { fleet } = useFleet()
  const user = useDriver()
  const { walkaround } = useLocalSearchParams<{ walkaround?: string }>()
  const [problem, setProblem] = useState<string | null>(null)

  const refuse = (message: string) => {
    signal('bad')
    setProblem(message)
  }
  const onRead = async (reading: TagReading) => {
    try {
      const tag = (await fleet.read((database) => findTag(database, reading.raw))) as TagPlace
      if (tag.kind !== 'known') return refuse(text(`tag.${tag.kind}`))
      if (tag.unitNumber === null) return refuse(text('tag.vehicle_gone'))
      let scan = ''
      await fleet.write(
        async (database) => {
          scan = await saveStartingScan(database, user, tag, reading)
        },
        { silent: true },
      )
      signal('good')
      if (isOpen()) router.replace({ pathname: '/begin', params: { vehicle: tag.vehicleId, scan, walkaround } })
    } catch {
      refuse(text('something_wrong'))
    }
  }

  return (
    <Screen>
      {problem === null ? (
        <Scanner
          hold={text('tag.hold')}
          aim={text('tag.start')}
          why={text('tag.need_camera')}
          onRead={(reading) => void onRead(reading)}
        />
      ) : (
        <>
          <Problem>{problem}</Problem>
          <Button label={text('tag.again')} onPress={() => setProblem(null)} />
        </>
      )}
    </Screen>
  )
}
