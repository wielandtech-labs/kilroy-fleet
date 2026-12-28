// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useState } from 'react'
import { FlatList, Pressable, StyleSheet, Text, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { colors, touchHeight } from '../components/theme'
import { Field, Loading, Paragraph, Problem } from '../components/ui'
import { DataAge, StatusLabel, statusText } from '../components/VehicleStatus'
import { useFleetData } from '../fleet/context'
import { text } from '../text'

/** The vehicles on this phone. Only the rows on the screen are drawn, because a fleet can be large. */
export default function Vehicles() {
  const router = useRouter()
  const insets = useSafeAreaInsets()
  const [search, setSearch] = useState('')
  const { data, failed } = useFleetData('vehicles', (database) => database.vehicles())
  if (data === undefined && !failed) return <Loading />
  const wanted = search.trim().toLowerCase()
  return (
    <FlatList
      style={styles.list}
      contentContainerStyle={[
        styles.content,
        { paddingBottom: 24 + insets.bottom, paddingLeft: 20 + insets.left, paddingRight: 20 + insets.right },
      ]}
      keyboardShouldPersistTaps="handled"
      data={data?.filter(({ unit_number }) => unit_number.toLowerCase().includes(wanted)) ?? []}
      keyExtractor={({ id }) => id}
      ListHeaderComponent={
        <View style={styles.head}>
          {failed && <Problem>{text('vehicles.failed')}</Problem>}
          <DataAge />
          <Field label={text('vehicles.search')} value={search} onChangeText={setSearch} autoCorrect={false} />
        </View>
      }
      ListEmptyComponent={failed ? undefined : <Paragraph>{text('vehicles.none')}</Paragraph>}
      renderItem={({ item }) => (
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`${item.unit_number}, ${statusText(item.vehicle_status)}`}
          onPress={() => router.push({ pathname: '/vehicle', params: { id: item.id } })}
          style={({ pressed }) => [styles.row, pressed && styles.pressed]}
        >
          <Text style={styles.unit}>{item.unit_number}</Text>
          <StatusLabel status={item.vehicle_status} />
        </Pressable>
      )}
    />
  )
}

const styles = StyleSheet.create({
  list: { flex: 1, backgroundColor: colors.background },
  content: { paddingTop: 24, gap: 12, width: '100%', maxWidth: 640, alignSelf: 'center' },
  head: { gap: 20, marginBottom: 8 },
  row: { minHeight: touchHeight, gap: 6, padding: 14, borderRadius: 8, borderWidth: 1, borderColor: colors.border },
  pressed: { opacity: 0.7 },
  unit: { fontSize: 20, lineHeight: 28, fontWeight: '600', color: colors.text },
})
