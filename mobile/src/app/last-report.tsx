// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import { StyleSheet, Text, View } from 'react-native'
import { themed } from '../components/theme'
import { localTime } from '../components/time'
import { Button, Heading, Loading, Notice, Paragraph, Problem, Screen } from '../components/ui'
import { useIsOpen } from '../components/useIsOpen'
import { useTask } from '../components/useTask'
import { DataAge, describe, OpenDefects } from '../components/VehicleStatus'
import { useFleet, useFleetData, useQueue } from '../fleet/context'
import { text } from '../text'
import { useDriver } from '../walkaround/context'
import { loadReview, needsSignature, reviewStatement, type SeenDefect, type SeenReport } from '../walkaround/lastReport'
import { addTrailer, loadCandidate, startWalkaround } from '../walkaround/walkaround'

/**
 * What the driver has to know before a pre-trip. If the last report of the vehicle listed defects,
 * they sign that they reviewed it. Then the inspection starts, or joins the walkaround.
 */
export default function LastReport() {
  const { vehicle: vehicleId, scan: scanId, walkaround: walkaroundId } = useLocalSearchParams<{
    vehicle: string
    scan?: string
    walkaround?: string
  }>()
  const router = useRouter()
  const isOpen = useIsOpen()
  const { fleet } = useFleet()
  const { queue } = useQueue()
  const user = useDriver()
  const { data, failed } = useFleetData(vehicleId, async (database) => {
    const candidate = await loadCandidate(database, vehicleId)
    return candidate && { vehicle: candidate.vehicle, review: await loadReview(database, candidate.vehicle) }
  })
  const { busy, problem, run } = useTask(() => text('last_report.not_started'))

  if (data === undefined && !failed) return <Loading />
  if (!data) return <Screen>{failed ? <Problem>{text('vehicles.failed')}</Problem> : <Paragraph>{text('vehicles.not_here')}</Paragraph>}</Screen>
  const { vehicle, review } = data
  const { report, others } = review
  const signing = needsSignature(review)
  const statement = reviewStatement(vehicle)

  const button = walkaroundId === undefined ? (signing ? 'sign' : 'start') : signing ? 'sign_and_add' : 'add'

  const start = () =>
    run(async () => {
      const inspection = { user, vehicleId, scanId, ...(signing && { review: { seen: review, statement } }) }
      let id = walkaroundId ?? ''
      await fleet.write(async (database) => {
        if (walkaroundId === undefined) id = await startWalkaround(database, 'pre_trip', inspection)
        else await addTrailer(database, walkaroundId, inspection)
      })
      if (signing) void queue.send()
      if (!isOpen()) return
      if (walkaroundId === undefined) {
        router.dismissTo('/home')
        router.push({ pathname: '/walkaround', params: { id } })
      } else {
        router.dismissTo({ pathname: '/walkaround', params: { id } })
      }
    })

  return (
    <Screen>
      <Heading>{vehicle.unit_number}</Heading>
      <DataAge />
      {report ? <Report report={report} /> : <Paragraph>{text(report === null ? 'last_report.none' : 'last_report.unknown')}</Paragraph>}
      {others.length > 0 && (
        <>
          <Heading>{text('last_report.others')}</Heading>
          {others.map((defect) => (
            <Defect key={defect.id} defect={defect} />
          ))}
        </>
      )}
      <OpenDefects vehicle={vehicle} except={report?.defects.map(({ id }) => id)} />
      {signing && (
        <>
          <Heading>{text('review.sign_title')}</Heading>
          <Notice>{statement}</Notice>
          <Paragraph quiet>{text('last_report.every_answer')}</Paragraph>
        </>
      )}
      {problem !== null && <Problem>{problem}</Problem>}
      <Button label={text(`last_report.${button}`)} busy={busy} onPress={() => void start()} />
    </Screen>
  )
}

function Report({ report: { type, completedAt, defects, amendments } }: { report: SeenReport }) {
  return (
    <>
      <Heading>{text('last_report.title')}</Heading>
      <Paragraph>{text('last_report.completed', { type: text(`type.${type}`), time: localTime(completedAt) })}</Paragraph>
      {defects.length === 0 && <Paragraph>{text('last_report.no_defects')}</Paragraph>}
      {/* One defect can be there twice, if it was reported twice. */}
      {defects.map((defect, index) => (
        <Defect key={index} defect={defect} />
      ))}
      {amendments.map(({ id, created_at, text: added }) => (
        <Paragraph key={id}>
          {text('last_report.amendment', { time: localTime(created_at) })}
          {'\n'}
          {added}
        </Paragraph>
      ))}
    </>
  )
}

/** A reported defect and its repair certification, if this phone knows of one. */
function Defect({ defect }: { defect: SeenDefect }) {
  const styles = useStyles()
  const { certification } = defect
  return (
    <View style={styles.defect}>
      <Paragraph>
        {text(`vehicle.${defect.severity}`)}
        {'\n'}
        {describe(defect)}
      </Paragraph>
      {certification === null ? (
        <Text style={styles.uncertified}>{text('last_report.not_certified')}</Text>
      ) : (
        <Paragraph>
          {text(`last_report.${certification.kind}`, { time: localTime(certification.signed_at) })}
          {certification.reason !== undefined && `\n${text('last_report.reason', { reason: certification.reason })}`}
          {`\n${text('last_report.signed_text', { statement: certification.statement })}`}
        </Paragraph>
      )}
    </View>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    defect: { gap: 8, padding: 16, borderRadius: 8, borderWidth: 1, borderColor: colors.border },
    uncertified: { fontSize: 18, lineHeight: 26, fontWeight: '600', color: colors.problem },
  }),
)
