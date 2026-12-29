// SPDX-License-Identifier: Apache-2.0
import { StatusBar } from 'expo-status-bar'
import { useState } from 'react'
import { Modal, StyleSheet, Text, View } from 'react-native'
import type { VehicleStatus } from '../../api/client.gen'
import { useFleet } from '../fleet/context'
import { openDefects, type KnownVehicle } from '../fleet/status'
import { text } from '../text'
import { themed } from './theme'
import { localTime } from './time'
import { Button, Heading, Paragraph, Screen } from './ui'

/** The status in words. The color only repeats it, and is never green. */
export function StatusLabel({ status }: { status: VehicleStatus | null }) {
  const styles = useStyles()
  return <Text style={[styles.label, styles[status ?? 'ok']]}>{statusText(status)}</Text>
}

export const statusText = (status: VehicleStatus | null) => text(`status.${status ?? 'unknown'}`)

interface Problem {
  id: string
  zone_name: string | null
  component_name: string | null
  note: string
}

export const describe = ({ zone_name: zone, component_name: component, note }: Omit<Problem, 'id'>) =>
  zone === null || component === null ? note : text('vehicle.defect', { zone, component, note })

/** How old the fleet data is. What the phone does not know yet can matter to the driver. */
function useDataAge(): string {
  const { syncedAt } = useFleet().state
  if (syncedAt === null) return text('vehicle.never')
  return text('vehicle.age', { time: localTime(syncedAt) })
}

export function DataAge() {
  return <Paragraph quiet>{useDataAge()}</Paragraph>
}

/** Every open defect of a vehicle, with those that were reported on this phone, but not those in `except`. */
export function OpenDefects({ vehicle, except = [] }: { vehicle: KnownVehicle; except?: string[] }) {
  const here = new Set(vehicle.reports.map(({ id }) => id))
  const all = openDefects(vehicle).filter(({ id }) => !except.includes(id))
  if (all.length === 0) return null
  return (
    <>
      <Heading>{text(except.length > 0 ? 'last_report.other_open' : 'vehicle.defects')}</Heading>
      {all.map((defect) => (
        <Paragraph key={defect.id}>
          {text(`vehicle.${defect.severity}`)}
          {'\n'}
          {describe(defect)}
          {here.has(defect.id) && `\n${text('vehicle.reported_here')}`}
        </Paragraph>
      ))}
    </>
  )
}

/**
 * Covers the whole screen while a vehicle must not be operated, until the driver has read why.
 * It comes back when there is another reason. It never stops an inspection.
 */
export function DoNotOperateNotice({ vehicle }: { vehicle: KnownVehicle }) {
  const age = useDataAge()
  const styles = useStyles()
  const [read, setRead] = useState<string[]>([])
  const reasons = openDefects(vehicle)
    .filter(({ severity }) => severity === 'safety')
    .map((defect) => ({ id: defect.id, reason: describe(defect) }))
  if (vehicle.hold !== null) reasons.unshift({ id: vehicle.hold.id, reason: text('vehicle.hold', { reason: vehicle.hold.reason }) })

  // A defect that was dealt with and then reopened is a new reason, with the same ID.
  const stillRead = read.filter((id) => reasons.some((reason) => reason.id === id))
  if (stillRead.length < read.length) setRead(stillRead)
  if (vehicle.vehicle_status !== 'do_not_operate' || reasons.length === stillRead.length) return null

  const close = () => setRead(reasons.map(({ id }) => id))
  return (
    <Modal onRequestClose={close}>
      <StatusBar style="light" />
      <Screen danger>
        <Text style={styles.unit}>{vehicle.unit_number}</Text>
        <Text accessibilityRole="header" style={styles.title}>
          {text('do_not_operate.title')}
        </Text>
        <View style={styles.reasons}>
          <Text accessibilityRole="header" style={styles.reasonsTitle}>
            {text('do_not_operate.reasons')}
          </Text>
          {reasons.map(({ id, reason }) => (
            <Text key={id} style={styles.reason}>
              {reason}
            </Text>
          ))}
        </View>
        <Text style={styles.reason}>{text('do_not_operate.only')}</Text>
        <Text style={styles.reason}>{text('do_not_operate.inspect')}</Text>
        <Text style={styles.reason}>{age}</Text>
        <Button label={text('do_not_operate.continue')} onPress={close} secondary />
      </Screen>
    </Modal>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    label: {
      alignSelf: 'flex-start',
      fontSize: 16,
      lineHeight: 23,
      fontWeight: '600',
      paddingHorizontal: 12,
      paddingVertical: 4,
      borderRadius: 6,
      overflow: 'hidden',
    },
    ok: { color: colors.text, backgroundColor: colors.noticeBackground },
    open_defects: { color: colors.problem, backgroundColor: colors.problemBackground },
    do_not_operate: { color: colors.onDanger, backgroundColor: colors.danger },
    unit: { fontSize: 26, lineHeight: 34, fontWeight: '600', color: colors.onDanger },
    title: { fontSize: 40, lineHeight: 48, fontWeight: '800', color: colors.onDanger },
    reasons: { gap: 12 },
    reasonsTitle: { fontSize: 22, lineHeight: 30, fontWeight: '700', color: colors.onDanger },
    reason: { fontSize: 18, lineHeight: 26, color: colors.onDanger },
  }),
)
