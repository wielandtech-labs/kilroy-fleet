// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams } from 'expo-router'
import { Heading, Loading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { DataAge, DoNotOperateNotice, OpenDefects, StatusLabel } from '../components/VehicleStatus'
import { useFleet, useFleetData } from '../fleet/context'
import { text } from '../text'

/** What the phone knows about one vehicle. */
export default function Vehicle() {
  const { id } = useLocalSearchParams<{ id: string }>()
  const { fleet } = useFleet()
  const { data: vehicle, failed } = useFleetData(id, (database) => database.vehicle(id))
  if (vehicle === undefined && !failed) return <Loading />
  return (
    <Screen onRefresh={() => fleet.sync()}>
      {failed && <Problem>{text('vehicles.failed')}</Problem>}
      {vehicle === null && <Paragraph>{text('vehicles.not_here')}</Paragraph>}
      {vehicle && (
        <>
          <Heading>{vehicle.unit_number}</Heading>
          <StatusLabel status={vehicle.vehicle_status} />
          {vehicle.removed && <Problem>{text('vehicles.removed')}</Problem>}
          {vehicle.hold !== null && <Notice>{text('vehicle.hold', { reason: vehicle.hold.reason })}</Notice>}
          <OpenDefects vehicle={vehicle} />
          <DataAge />
          <DoNotOperateNotice key={vehicle.id} vehicle={vehicle} />
        </>
      )}
    </Screen>
  )
}
