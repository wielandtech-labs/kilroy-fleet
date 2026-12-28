// SPDX-License-Identifier: Apache-2.0
import { Stack, useLocalSearchParams, useRouter } from 'expo-router'
import { useState } from 'react'
import type { NoScanReason, TemplateZone } from '../../api/client.gen'
import { Checklist, Photos } from '../components/Checklist'
import { signal } from '../components/signal'
import { Button, Heading, Loading, Notice, Paragraph, Problem, Screen, Success } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useTask } from '../components/useTask'
import { useFleet } from '../fleet/context'
import { text } from '../text'
import { useInspection } from '../walkaround/context'
import { useNfcSetting } from '../walkaround/nfc'
import { Scanner } from '../walkaround/scanner'
import { findTag, type TagPlace } from '../walkaround/tags'
import { isOpen, saveFailedScan, saveScan, type Inspection, type TagReading } from '../walkaround/walkaround'

/** The step `scan` or `reason` comes before the checklist. Without one, what is recorded decides. */
type Step = 'scan' | 'reason'

/** One zone of one vehicle: its scan, and then its checklist. */
export default function Zone() {
  const { inspection: inspectionId, zone: zoneId, step } = useLocalSearchParams<{ inspection: string; zone: string; step?: Step }>()
  const router = useRouter()
  const isCurrent = useIsOpen()
  const { data: inspection, failed } = useInspection(inspectionId)
  if (inspection === undefined && !failed) return <Loading />
  const zone = inspection?.version.zones.find(({ id }) => id === zoneId)
  if (!inspection || zone === undefined) {
    return <Screen>{failed ? <Problem>{text('vehicles.failed')}</Problem> : <Paragraph>{text('walkaround.gone')}</Paragraph>}</Screen>
  }
  const goTo = (next: Step | undefined) => {
    if (isCurrent()) router.setParams({ step: next })
  }
  const props = { inspection, zone, goTo }
  return (
    <Screen>
      <Stack.Screen options={{ title: inspection.vehicle.unit_number }} />
      {failed && <Problem>{text('vehicles.failed')}</Problem>}
      <Heading>{zone.name}</Heading>
      {step === 'reason' ? <Reasons {...props} /> : step === 'scan' || !isOpen(zone, inspection) ? <Scan {...props} /> : <Open {...props} />}
    </Screen>
  )
}

interface StepProps {
  inspection: Inspection
  zone: TemplateZone
  goTo: (step: Step | undefined) => void
}

/** Says where a tag belongs that is not the one of this zone. */
function describeOther(tag: Exclude<TagPlace, { kind: 'unknown' }>, current: string): string {
  if (tag.kind === 'not_a_tag') return text('tag.not_a_tag')
  if (tag.unitNumber === null) return text('tag.wrong_vehicle_gone', { current })
  if (tag.zoneName === null) return text('tag.wrong_zone_unknown', { unit: tag.unitNumber, current })
  return text('tag.wrong', { unit: tag.unitNumber, zone: tag.zoneName, current })
}

function Scan({ inspection, zone, goTo }: StepProps) {
  const { fleet } = useFleet()
  const [problem, setProblem] = useState<string | null>(null)

  const refuse = (message: string) => {
    signal('bad')
    setProblem(message)
  }
  const onRead = async (reading: TagReading) => {
    try {
      const tag = (await fleet.read((database) => findTag(database, reading.raw))) as TagPlace
      const here = tag.kind === 'known' && tag.vehicleId === inspection.vehicle.id && tag.zoneId === zone.id
      if (!here && tag.kind !== 'unknown') return refuse(describeOther(tag, zone.name))
      await fleet.write((database) => saveScan(database, inspection.id, zone.id, reading, here))
      signal('good')
      goTo(undefined)
    } catch {
      refuse(text('answer.not_saved'))
    }
  }

  return (
    <>
      {problem === null ? (
        <Scanner
          hold={text('zone.hold', { zone: zone.name })}
          aim={text('zone.scan', { zone: zone.name })}
          why={text('tag.need_camera_zone')}
          onRead={(reading) => void onRead(reading)}
        />
      ) : (
        <>
          <Problem>{problem}</Problem>
          <Button label={text('tag.again')} onPress={() => setProblem(null)} />
        </>
      )}
      <Button label={text('zone.cannot_scan')} onPress={() => goTo('reason')} secondary />
    </>
  )
}

const reasons: NoScanReason[] = ['tag_missing', 'tag_unreadable', 'phone_no_nfc', 'other']

function Reasons({ inspection, zone, goTo }: StepProps) {
  const router = useRouter()
  const isCurrent = useIsOpen()
  const { fleet } = useFleet()
  const { busy, problem, run } = useTask(() => text('answer.not_saved'))
  const hasNoNfc = useNfcSetting() === 'none'
  // The reason opens the checklist at once, so that nothing that happens to the photo can block it.
  const choose = (reason: NoScanReason) =>
    run(async () => {
      let scan = ''
      await fleet.write(async (database) => {
        scan = await saveFailedScan(database, inspection.id, zone.id, reason)
      })
      goTo(undefined)
      if (isCurrent()) router.push({ pathname: '/photo', params: { inspection: inspection.id, scan } })
    })
  return (
    <>
      <Paragraph>{text('zone.why')}</Paragraph>
      <Paragraph quiet>{text('zone.why_hint')}</Paragraph>
      {problem !== null && <Problem>{problem}</Problem>}
      {reasons.filter((reason) => reason !== 'phone_no_nfc' || hasNoNfc).map((reason) => (
        <Button key={reason} label={text(`reason.${reason}`)} disabled={busy} onPress={() => void choose(reason)} />
      ))}
      <Button label={text('zone.back_to_scan')} onPress={() => goTo('scan')} secondary />
    </>
  )
}

function Open({ inspection, zone, goTo }: StepProps) {
  const router = useRouter()
  const scans = inspection.scans.filter(({ zoneId }) => zoneId === zone.id)
  const read = scans.filter(({ method }) => method !== 'none')
  const failed = read.length === 0 ? scans.at(-1) : undefined
  return (
    <>
      {read.some(({ tagKnown }) => tagKnown) && <Success>{text('zone.scanned', { zone: zone.name })}</Success>}
      {read.length > 0 && !read.some(({ tagKnown }) => tagKnown) && <Notice>{text('zone.unknown_tag')}</Notice>}
      {failed !== undefined && (
        <>
          <Notice>{text('zone.unverified', { reason: text(`reason.${failed.reason!}`) })}</Notice>
          <Photos photos={failed.photos} describe={(number) => text('answer.scan_photo_number', { number })} />
          <Button
            label={text('zone.add_scan_photo')}
            onPress={() => router.push({ pathname: '/photo', params: { inspection: inspection.id, scan: failed.id } })}
            secondary
          />
        </>
      )}
      {scans.length > 0 && !read.some(({ tagKnown }) => tagKnown) && (
        <Button label={text(failed === undefined ? 'zone.back_to_scan' : 'zone.scan_after_all')} onPress={() => goTo('scan')} secondary />
      )}
      <Checklist inspection={inspection} zone={zone} />
      <Button label={text('zone.finished')} onPress={() => router.back()} />
    </>
  )
}
