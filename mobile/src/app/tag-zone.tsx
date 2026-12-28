// SPDX-License-Identifier: Apache-2.0
import { Stack, useLocalSearchParams, useRouter } from 'expo-router'
import { useState } from 'react'
import type { Tag, VehicleZone } from '../../api/client.gen'
import { signal } from '../components/signal'
import { Button, Field, Heading, Loading, Notice, Paragraph, Problem, Screen, Success } from '../components/ui'
import { useTask } from '../components/useTask'
import { useFleet } from '../fleet/context'
import { useSession } from '../session/context'
import { describeProblem, lookUp, nextZone, putTag, tagCode, withTag, type TaggedVehicle, type UsableTag } from '../tagging/tagging'
import { TagProgress } from '../tagging/TagProgress'
import { useTaggedVehicle } from '../tagging/useTaggedVehicle'
import { text } from '../text'
import { Scanner } from '../walkaround/scanner'

/** For admins: scans a tag for one zone, asks, and saves it. Then it goes on with the next zone. */
export default function TagZone() {
  const { vehicle: vehicleId, zone: zoneId } = useLocalSearchParams<{ vehicle: string; zone: string }>()
  const { vehicle, setVehicle, problem, load } = useTaggedVehicle(vehicleId)
  const { fleet } = useFleet()
  /** The zone that got its tag on this screen. */
  const [saved, setSaved] = useState<string | null>(null)
  if (vehicle === undefined && problem === null) return <Loading />
  const zone = vehicle?.zones.find(({ zone_id }) => zone_id === zoneId)
  const onSaved = (tag: Tag) => {
    setVehicle((before) => before && withTag(before, zoneId, tag))
    setSaved(zoneId)
    // Drivers' phones learn of it with their next sync, and so does this one.
    void fleet.sync()
  }
  return (
    <Screen>
      <Stack.Screen options={{ title: vehicle?.unitNumber ?? '' }} />
      {problem !== null && (
        <>
          <Problem>{problem}</Problem>
          <Button label={text('tagging.retry')} onPress={() => void load()} />
        </>
      )}
      {vehicle && !zone?.in_use && <Paragraph>{text('tagging.zone_gone')}</Paragraph>}
      {vehicle && zone?.in_use && (
        <>
          <Heading>{zone.name}</Heading>
          <TagProgress vehicle={vehicle} />
          {saved === zoneId ? (
            <Saved vehicle={vehicle} zone={zone} />
          ) : (
            <Assign key={zoneId} vehicle={vehicle} zone={zone} onSaved={onSaved} onChanged={load} />
          )}
        </>
      )}
    </Screen>
  )
}

interface AssignProps {
  vehicle: TaggedVehicle
  zone: VehicleZone
  onSaved: (tag: Tag) => void
  /** Loads the vehicle again, because someone else changed something. */
  onChanged: () => Promise<void>
}

function Assign({ vehicle, zone, onSaved, onChanged }: AssignProps) {
  const { session } = useSession()
  const [scanning, setScanning] = useState(true)
  const [found, setFound] = useState<UsableTag | null>(null)
  const [reason, setReason] = useState('')
  const { busy, problem, run } = useTask(describeProblem)
  const place = { unit: vehicle.unitNumber, zone: zone.name }

  const find = (raw: string) => {
    setScanning(false)
    void run(async () => {
      try {
        const result = await lookUp(session, vehicle.id, zone.zone_id, raw)
        signal(typeof result === 'string' ? 'bad' : 'good')
        if (typeof result === 'string') return result
        setFound(result)
      } catch (error) {
        signal('bad')
        throw error
      }
    })
  }
  const scanAgain = () => {
    setScanning(true)
    setFound(null)
  }
  const save = (tag: UsableTag) =>
    run(async () => {
      if (zone.tag !== undefined && reason.trim() === '') return text('tagging.reason_needed')
      const result = await putTag(session, vehicle.id, zone, tag, reason.trim())
      if (result !== null) return onSaved(result)
      setFound(null)
      await onChanged()
      return text('tagging.changed')
    })

  if (scanning) {
    return (
      <>
        {zone.tag && <Notice>{text('tagging.replaces', { code: tagCode(zone.tag) })}</Notice>}
        <Scanner
          hold={text('tagging.hold', place)}
          aim={text('tagging.scan', place)}
          why={text('tagging.need_camera')}
          onRead={(reading) => find(reading.raw)}
        />
      </>
    )
  }
  return (
    <>
      {found !== null && (
        <>
          <Success>{text('tagging.found', { code: tagCode(found.tag) })}</Success>
          {found.from !== null && <Notice>{text('tagging.in_use', { unit: found.from.unitNumber, zone: found.from.zoneName })}</Notice>}
          {zone.tag && (
            <>
              <Paragraph>{text('tagging.replaces', { code: tagCode(zone.tag) })}</Paragraph>
              <Field
                label={text('tagging.reason')}
                hint={text('tagging.reason_hint')}
                value={reason}
                onChangeText={setReason}
                maxLength={200}
              />
            </>
          )}
        </>
      )}
      {problem !== null && <Problem>{problem}</Problem>}
      {found !== null && (
        <Button
          label={text(zone.tag ? 'tagging.replace' : found.from ? 'tagging.move' : 'tagging.assign', place)}
          onPress={() => void save(found)}
          busy={busy}
        />
      )}
      {found === null && busy && <Paragraph>{text('tagging.looking')}</Paragraph>}
      <Button label={text('tag.again')} onPress={scanAgain} disabled={busy} secondary />
    </>
  )
}

function Saved({ vehicle, zone }: { vehicle: TaggedVehicle; zone: VehicleZone }) {
  const router = useRouter()
  const next = nextZone(vehicle, zone.zone_id)
  return (
    <>
      <Notice>{text('tagging.saved', { unit: vehicle.unitNumber, zone: zone.name, code: zone.tag ? tagCode(zone.tag) : '' })}</Notice>
      {next !== undefined && (
        <Button label={text('tagging.next', { zone: next.name })} onPress={() => router.setParams({ zone: next.zone_id })} />
      )}
      <Button
        label={text('tagging.all_zones', { unit: vehicle.unitNumber })}
        onPress={() => router.dismissTo({ pathname: '/tag-vehicle', params: { vehicle: vehicle.id } })}
        secondary
      />
      <Button label={text('tagging.other_vehicle')} onPress={() => router.dismissTo('/tag-pick')} secondary={next !== undefined} />
    </>
  )
}
