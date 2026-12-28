// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useState } from 'react'
import { VehicleList } from '../components/VehicleList'

/** What the phone knows about every vehicle. */
export default function Vehicles() {
  const router = useRouter()
  const [search, setSearch] = useState('')
  return (
    <VehicleList
      search={search}
      onSearch={setSearch}
      onPick={(id) => router.push({ pathname: '/vehicle', params: { id } })}
    />
  )
}
