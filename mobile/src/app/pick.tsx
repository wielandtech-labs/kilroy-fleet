// SPDX-License-Identifier: Apache-2.0
import { Stack, useLocalSearchParams, useRouter } from 'expo-router'
import { Button } from '../components/ui'
import { VehicleList } from '../components/VehicleList'
import { text } from '../text'

/** Chooses the vehicle for a new walkaround, or a trailer for the walkaround in the parameters. */
export default function Pick() {
  const router = useRouter()
  const { walkaround, search = '' } = useLocalSearchParams<{ walkaround?: string; search?: string }>()
  return (
    <>
      {walkaround !== undefined && <Stack.Screen options={{ title: text('pick.trailer_title') }} />}
      <VehicleList
        head={
          <Button
            label={text(walkaround === undefined ? 'pick.scan' : 'pick.scan_trailer')}
            onPress={() => router.push({ pathname: '/scan-tag', params: { walkaround } })}
          />
        }
        search={search}
        onSearch={(value) => router.setParams({ search: value })}
        onPick={(vehicle) => router.push({ pathname: '/begin', params: { vehicle, walkaround } })}
      />
    </>
  )
}
