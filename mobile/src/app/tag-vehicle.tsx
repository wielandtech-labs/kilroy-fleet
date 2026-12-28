// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import type { VehicleZone } from '../../api/client.gen'
import { Button, Heading, Loading, Paragraph, Problem, Screen } from '../components/ui'
import { hasTag, needsTag, tagCode } from '../tagging/tagging'
import { TagProgress } from '../tagging/TagProgress'
import { useTaggedVehicle } from '../tagging/useTaggedVehicle'
import { text } from '../text'

function describe(zone: VehicleZone): string {
  const state = zone.tag === undefined ? 'no_tag' : zone.tag.status === 'damaged' ? 'damaged_tag' : 'has_tag'
  const what = text(`tagging.${state}`, { zone: zone.name, code: zone.tag ? tagCode(zone.tag) : '' })
  return needsTag(zone) ? what : `${what}. ${text('tagging.no_scan')}`
}

/** For admins: the zones of one vehicle, and which of them have a tag. */
export default function TagVehicle() {
  const { vehicle: id } = useLocalSearchParams<{ vehicle: string }>()
  const router = useRouter()
  const { vehicle, problem, load } = useTaggedVehicle(id)
  if (vehicle === undefined && problem === null) return <Loading />
  return (
    <Screen onRefresh={load}>
      {problem !== null && (
        <>
          <Problem>{problem}</Problem>
          <Button label={text('tagging.retry')} onPress={() => void load()} />
        </>
      )}
      {vehicle && (
        <>
          <Heading>{vehicle.unitNumber}</Heading>
          <TagProgress vehicle={vehicle} />
          {vehicle.zones.map((zone) =>
            zone.in_use ? (
              <Button
                key={zone.zone_id}
                label={describe(zone)}
                onPress={() => router.push({ pathname: '/tag-zone', params: { vehicle: id, zone: zone.zone_id } })}
                secondary={hasTag(zone) || !needsTag(zone)}
              />
            ) : (
              <Paragraph key={zone.zone_id}>{text('tagging.not_in_use', { zone: zone.name })}</Paragraph>
            ),
          )}
        </>
      )}
    </Screen>
  )
}
