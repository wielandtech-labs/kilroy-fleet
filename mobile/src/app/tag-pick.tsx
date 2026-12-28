// SPDX-License-Identifier: Apache-2.0
import { useLocalSearchParams, useRouter } from 'expo-router'
import { Paragraph } from '../components/ui'
import { VehicleList } from '../components/VehicleList'
import { text } from '../text'

/** For admins: chooses the vehicle that gets tags. */
export default function TagPick() {
  const router = useRouter()
  const { search = '' } = useLocalSearchParams<{ search?: string }>()
  return (
    <VehicleList
      head={<Paragraph>{text('tagging.intro')}</Paragraph>}
      search={search}
      onSearch={(value) => router.setParams({ search: value })}
      onPick={(vehicle) => router.push({ pathname: '/tag-vehicle', params: { vehicle } })}
    />
  )
}
