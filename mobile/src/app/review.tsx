// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import { Fragment } from 'react'
import { Button, Heading, Loading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useTask } from '../components/useTask'
import { WalkaroundGone } from '../components/WalkaroundGone'
import { useFleet, useQueue } from '../fleet/context'
import { deletePhotoFile } from '../photos/photos'
import { isFinished, signWalkaround, statementFor, unverifiedZones, type UnverifiedZone } from '../sending/sign'
import { countedText, text } from '../text'
import { useDriver, useWalkaround } from '../walkaround/context'
import { stillThere, type Answer, type Inspection } from '../walkaround/walkaround'

/** What the driver is about to sign: the defects and unverified zones of every vehicle, and the statement. */
export default function Review() {
  const { id } = useLocalSearchParams<{ id: string }>()
  const router = useRouter()
  const isOpen = useIsOpen()
  const user = useDriver()
  const { fleet } = useFleet()
  const { queue } = useQueue()
  const { data: walkaround, failed } = useWalkaround(id)
  const { busy, problem, run } = useTask(() => text('answer.not_saved'))

  if (walkaround === undefined && !failed) return <Loading />
  if (!walkaround) return failed ? <Screen><Problem>{text('vehicles.failed')}</Problem></Screen> : <WalkaroundGone id={id} />
  const statement = statementFor(walkaround)

  const sign = () =>
    run(async () => {
      let unused: string[] = []
      await fleet.write(async (database) => {
        unused = await signWalkaround(database, user, id, statement)
      })
      void queue.send()
      if (isOpen()) {
        router.dismissTo('/home')
        router.push({ pathname: '/outbox', params: { signed: id } })
      }
      for (const photo of unused) deletePhotoFile(photo)
    })

  return (
    <Screen>
      <Paragraph>{text('review.intro')}</Paragraph>
      {walkaround.inspections.map((inspection) => (
        <Fragment key={inspection.id}>
          <Heading>{inspection.vehicle.unit_number}</Heading>
          <Defects inspection={inspection} />
          <Unverified zones={unverifiedZones(inspection)} />
        </Fragment>
      ))}
      {isFinished(walkaround) ? (
        <>
          <Heading>{text('review.sign_title')}</Heading>
          <Notice>{statement}</Notice>
          <Paragraph quiet>{text('review.locked')}</Paragraph>
          {problem !== null && <Problem>{problem}</Problem>}
          <Button label={text('review.sign')} onPress={() => void sign()} busy={busy} />
        </>
      ) : (
        <Problem>{text('review.unfinished')}</Problem>
      )}
      <Button label={text('review.back')} onPress={() => router.back()} disabled={busy} secondary />
    </Screen>
  )
}

/** What the driver first reported, if they say that a defect is still there. */
function before(inspection: Inspection, answer: Answer): string {
  const known = stillThere(inspection, answer)
  return known === undefined ? '' : `\n${text('review.still_there', { note: known.note })}`
}

function Defects({ inspection }: { inspection: Inspection }) {
  const { version, answers } = inspection
  const defects = version.zones.flatMap((zone) =>
    zone.components.flatMap((component) => {
      const answer = answers.get(component.id)
      return answer?.result === 'defect' ? [{ zone, component, answer }] : []
    }),
  )
  if (defects.length === 0) return <Paragraph>{text('review.no_defects')}</Paragraph>
  return defects.map(({ zone, component, answer }) => (
    <Problem key={component.id}>
      {text(`vehicle.${component.default_severity}`)}
      {'\n'}
      {text('vehicle.defect', { zone: zone.name, component: component.name, note: answer.note.trim() })}
      {before(inspection, answer)}
      {answer.photos.length > 0 && `\n${countedText('review.photos', answer.photos.length)}`}
      {answer.photos.length === 0 && answer.noPhotoReason !== null && `\n${text('review.no_photo', { reason: text(`no_photo_reason.${answer.noPhotoReason}`) })}`}
    </Problem>
  ))
}

function Unverified({ zones }: { zones: UnverifiedZone[] }) {
  return zones.map(({ name, reason }) => (
    <Paragraph key={name}>
      {reason === null
        ? text('review.unknown_tag', { zone: name })
        : text('review.unverified', { zone: name, reason: text(`reason.${reason}`) })}
    </Paragraph>
  ))
}
