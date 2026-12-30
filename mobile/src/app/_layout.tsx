// SPDX-License-Identifier: Apache-2.0
import { Stack } from 'expo-router'
import { StatusBar } from 'expo-status-bar'
import { useColors } from '../components/theme'
import { Loading } from '../components/ui'
import { FleetProvider } from '../fleet/context'
import { SessionProvider, useSession } from '../session/context'
import { isAdmin, type State } from '../session/session'
import { text } from '../text'
import { PlaceProvider, useSavePlace } from '../walkaround/place'

export default function Layout() {
  return (
    <SessionProvider>
      <FleetProvider>
        <PlaceProvider>
          <StatusBar style="auto" />
          <Screens />
        </PlaceProvider>
      </FleetProvider>
    </SessionProvider>
  )
}

const signedIn: [string, ...string[]] = [
  'home',
  'vehicles',
  'vehicle',
  'pick',
  'scan-tag',
  'begin',
  'last-report',
  'walkaround',
  'zone',
  'photo',
  'review',
  'outbox',
]
const adminOnly = ['tag-pick', 'tag-vehicle', 'tag-zone', 'set-up-pins']

/** The screen that fits the state, and the ones that can be opened from it. */
function screensFor(state: State): [string, ...string[]] {
  const { updateRequired, server, proposed, account } = state
  if (updateRequired) return ['update']
  if (server === null) return proposed === null ? ['connect', 'scan'] : ['connect', 'scan', 'confirm']
  if (!account?.tokens) return ['sign-in']
  return isAdmin(state) ? [...signedIn, ...adminOnly] : signedIn
}

/** Opens only the screens that fit the state, so no link can skip a step. */
function Screens() {
  const { state } = useSession()
  const colors = useColors()
  const savePlace = useSavePlace()
  if (!state.loaded) return <Loading />

  const organization = state.server?.organizationName ?? ''
  const titles = {
    index: '',
    connect: text('product'),
    scan: text('scan.title'),
    confirm: text('connect.title'),
    'sign-in': organization,
    home: organization,
    vehicles: text('vehicles.title'),
    vehicle: '',
    pick: text('pick.title'),
    'scan-tag': text('tag.title'),
    begin: text('begin.title'),
    'last-report': text('last_report.title'),
    walkaround: '',
    zone: '',
    photo: text('photo.title'),
    review: text('review.title'),
    outbox: text('sending.title'),
    'tag-pick': text('tagging.title'),
    'tag-vehicle': text('tagging.title'),
    'tag-zone': '',
    'set-up-pins': text('set_up_pins.open'),
    update: text('product'),
  }
  const allowed = screensFor(state)
  return (
    <Stack
      screenOptions={{
        // Newer iPhones would otherwise draw the header over the top of the page.
        headerTransparent: false,
        headerStyle: { backgroundColor: colors.background },
        headerTintColor: colors.action,
        headerTitleStyle: { color: colors.text },
        contentStyle: { backgroundColor: colors.background },
      }}
      screenListeners={{ state: ({ data }) => savePlace(data.state) }}
    >
      {Object.entries(titles).map(([name, title]) => (
        <Stack.Protected key={name} guard={allowed.includes(name)} redirectTo={allowed[0]}>
          <Stack.Screen name={name} options={{ title }} />
        </Stack.Protected>
      ))}
    </Stack>
  )
}
