// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import type { InspectionType } from '../../api/client.gen'
import { Button, Heading, Loading, Paragraph, Problem, Screen, Success } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useTask } from '../components/useTask'
import { DataAge, DoNotOperateNotice, OpenDefects, StatusLabel } from '../components/VehicleStatus'
import { useFleet, useFleetData } from '../fleet/context'
import { text } from '../text'
import { useDriver, useWalkaround } from '../walkaround/context'
import {
  addTrailer,
  canBeTowed,
  hasStartingScan,
  loadCandidate,
  startWalkaround,
  trailerProblem,
  type Candidate,
  type Walkaround,
} from '../walkaround/walkaround'

/** Shows the chosen vehicle, and starts its inspection or adds it to a walkaround. A pre-trip starts with the last report. */
export default function Begin() {
  const { vehicle: vehicleId, scan: scanId, walkaround: walkaroundId } = useLocalSearchParams<{
    vehicle: string
    scan?: string
    walkaround?: string
  }>()
  const router = useRouter()
  const isOpen = useIsOpen()
  const { fleet } = useFleet()
  const user = useDriver()
  const { data: candidate, failed } = useFleetData(vehicleId, (database) => loadCandidate(database, vehicleId))
  const scanned = useFleetData(scanId ?? '', (database) => hasStartingScan(database, user, scanId ?? ''))
  const walkaround = useWalkaround(walkaroundId ?? '')
  const { busy, problem, run } = useTask()

  const reviewFirst = () =>
    router.push({ pathname: '/last-report', params: { vehicle: vehicleId, scan: scanId, walkaround: walkaroundId } })
  const start = (type: InspectionType) =>
    run(async () => {
      let id = ''
      await fleet.write(async (database) => {
        id = await startWalkaround(database, type, { user, vehicleId, scanId })
      })
      if (!isOpen()) return
      router.dismissTo('/home')
      router.push({ pathname: '/walkaround', params: { id } })
    })
  const add = (id: string) =>
    run(async () => {
      await fleet.write((database) => addTrailer(database, id, { user, vehicleId, scanId }))
      if (isOpen()) router.dismissTo({ pathname: '/walkaround', params: { id } })
    })

  if (failed || walkaround.failed) return <Screen><Problem>{text('vehicles.failed')}</Problem></Screen>
  if (candidate === undefined || walkaround.data === undefined) return <Loading />
  if (candidate === null) return <Screen><Paragraph>{text('vehicles.not_here')}</Paragraph></Screen>
  if (walkaroundId !== undefined && walkaround.data === null) return <Screen><Paragraph>{text('walkaround.gone')}</Paragraph></Screen>
  const { vehicle, typeName, siteName } = candidate
  return (
    <Screen>
      {scanned.data === true && <Success>{text('begin.scanned', { unit: vehicle.unit_number })}</Success>}
      <Heading>{vehicle.unit_number}</Heading>
      <Paragraph>{[typeName, siteName].filter((part) => part !== '').join(', ')}</Paragraph>
      <StatusLabel status={vehicle.vehicle_status} />
      <OpenDefects vehicle={vehicle} />
      <DataAge />
      {problem !== null && <Problem>{problem}</Problem>}
      {walkaround.data === null ? (
        <Types candidate={candidate} busy={busy} onStart={(type) => (type === 'pre_trip' ? reviewFirst() : void start(type))} />
      ) : (
        <Trailer
          candidate={candidate}
          walkaround={walkaround.data}
          busy={busy}
          onAdd={({ id, type }) => (type === 'pre_trip' ? reviewFirst() : void add(id))}
        />
      )}
      <DoNotOperateNotice key={vehicle.id} vehicle={vehicle} />
    </Screen>
  )
}

function Types({ candidate, busy, onStart }: { candidate: Candidate; busy: boolean; onStart: (type: InspectionType) => void }) {
  if (candidate.inspections.length === 0) return <Problem>{text('begin.no_types')}</Problem>
  return (
    <>
      <Heading>{text('begin.what')}</Heading>
      {candidate.inspections.map(({ type, ready }) =>
        ready ? (
          <Button key={type} label={text('begin.start', { type: text(`type.${type}`) })} disabled={busy} onPress={() => onStart(type)} />
        ) : (
          <Paragraph key={type}>{text('begin.not_ready', { type: text(`type.${type}`) })}</Paragraph>
        ),
      )}
    </>
  )
}

interface TrailerProps {
  candidate: Candidate
  walkaround: Walkaround
  busy: boolean
  onAdd: (walkaround: Walkaround) => void
}

function Trailer({ candidate: { vehicle, typeName, inspections }, walkaround, busy, onAdd }: TrailerProps) {
  const problem = trailerProblem(walkaround, vehicle.id)
  if (problem !== null) return <Problem>{text(`begin.${problem}`)}</Problem>
  if (!canBeTowed(typeName)) return <Problem>{text('begin.not_trailer', { unit: vehicle.unit_number, type: typeName })}</Problem>
  if (!inspections.some(({ type, ready }) => type === walkaround.type && ready)) {
    return <Problem>{text('begin.trailer_type', { type: text(`type.${walkaround.type}`) })}</Problem>
  }
  return <Button label={text('begin.add')} busy={busy} onPress={() => onAdd(walkaround)} />
}
