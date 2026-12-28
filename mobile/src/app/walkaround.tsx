// SPDX-License-Identifier: Apache-2.0
import { Stack, useLocalSearchParams, useRouter } from 'expo-router'
import { Fragment } from 'react'
import { Pressable, StyleSheet, Text, View } from 'react-native'
import type { TemplateZone } from '../../api/client.gen'
import { themed, touchHeight } from '../components/theme'
import { Button, Heading, Loading, Paragraph, Problem, Screen } from '../components/ui'
import { useTask } from '../components/useTask'
import { WalkaroundGone } from '../components/WalkaroundGone'
import { StatusLabel } from '../components/VehicleStatus'
import { isFinished } from '../sending/sign'
import { countedText, text } from '../text'
import { useDelete, useWalkaround } from '../walkaround/context'
import { canTow, maxTrailers, zoneState, type Inspection } from '../walkaround/walkaround'

/** The zones of every vehicle in a walkaround, in the order of the template. Any can be done first. */
export default function WalkaroundScreen() {
  const { id } = useLocalSearchParams<{ id: string }>()
  const router = useRouter()
  const { data: walkaround, failed } = useWalkaround(id)
  const { problem, run } = useTask()
  const confirmDelete = useDelete()

  if (walkaround === undefined && !failed) return <Loading />
  if (!walkaround) return failed ? <Screen><Problem>{text('vehicles.failed')}</Problem></Screen> : <WalkaroundGone id={id} />
  const { inspections, type } = walkaround

  const remove = ({ id: inspectionId, vehicle }: Inspection) =>
    confirmDelete(
      { inspectionId },
      { title: text('walkaround.remove_title', { unit: vehicle.unit_number }), message: text('walkaround.remove_text') },
      (task) => void run(task),
    )
  const removeAll = () =>
    confirmDelete(
      { walkaroundId: id },
      {
        title: text('walkaround.delete_title'),
        message: text('walkaround.delete_text', { units: inspections.map(({ vehicle }) => vehicle.unit_number).join(', ') }),
      },
      (task) =>
        void run(async () => {
          await task()
          router.dismissTo('/home')
        }),
    )

  return (
    <Screen>
      <Stack.Screen options={{ title: text(`type.${type}`) }} />
      {failed && <Problem>{text('vehicles.failed')}</Problem>}
      {problem !== null && <Problem>{problem}</Problem>}
      {inspections.map((inspection, index) => (
        <Fragment key={inspection.id}>
          <Heading>{inspection.vehicle.unit_number}</Heading>
          <Paragraph quiet>{inspection.typeName}</Paragraph>
          <StatusLabel status={inspection.vehicle.vehicle_status} />
          {inspection.version.zones.map((zone) => (
            <ZoneRow
              key={zone.id}
              zone={zone}
              inspection={inspection}
              onPress={() => router.push({ pathname: '/zone', params: { inspection: inspection.id, zone: zone.id } })}
            />
          ))}
          {index > 0 && (
            <Button
              label={text('walkaround.remove', { unit: inspection.vehicle.unit_number })}
              onPress={() => remove(inspection)}
              secondary
            />
          )}
        </Fragment>
      ))}
      {isFinished(walkaround) ? (
        <Button label={text('walkaround.review')} onPress={() => router.push({ pathname: '/review', params: { id } })} />
      ) : (
        <Paragraph quiet>{text('walkaround.not_ready')}</Paragraph>
      )}
      {canTow(inspections[0].typeName) && inspections.length <= maxTrailers && (
        <Button
          label={text('walkaround.add_trailer')}
          onPress={() => router.push({ pathname: '/pick', params: { walkaround: id } })}
          secondary
        />
      )}
      <Button label={text('walkaround.delete')} onPress={removeAll} secondary />
    </Screen>
  )
}

function stateText({ done, defects }: { done: boolean; defects: number }): string {
  if (defects === 0) return text(done ? 'walkaround.done' : 'walkaround.not_done')
  return countedText(done ? 'walkaround.done_defects' : 'walkaround.not_done_defects', defects)
}

function ZoneRow({ zone, inspection, onPress }: { zone: TemplateZone; inspection: Inspection; onPress: () => void }) {
  const styles = useStyles()
  const state = zoneState(zone, inspection)
  const defect = state.defects > 0
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`${zone.name}, ${stateText(state)}`}
      onPress={onPress}
      style={({ pressed }) => [styles.row, state.done && styles.done, defect && styles.defect, pressed && styles.pressed]}
    >
      <Text style={[styles.mark, defect && styles.defectText]}>{defect ? '!' : state.done ? '✓' : '○'}</Text>
      <View style={styles.words}>
        <Text style={styles.name}>{zone.name}</Text>
        <Text style={[styles.state, defect && styles.defectText]}>{stateText(state)}</Text>
      </View>
    </Pressable>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    row: {
      minHeight: touchHeight,
      flexDirection: 'row',
      alignItems: 'center',
      gap: 14,
      padding: 14,
      borderRadius: 8,
      borderWidth: 1,
      borderColor: colors.border,
    },
    done: { backgroundColor: colors.noticeBackground },
    defect: { backgroundColor: colors.problemBackground, borderColor: colors.problem },
    pressed: { opacity: 0.7 },
    mark: { minWidth: 24, fontSize: 24, lineHeight: 32, fontWeight: '700', textAlign: 'center', color: colors.text },
    words: { flex: 1 },
    name: { fontSize: 20, lineHeight: 28, fontWeight: '600', color: colors.text },
    state: { fontSize: 16, lineHeight: 23, color: colors.text },
    defectText: { color: colors.problem },
  }),
)
