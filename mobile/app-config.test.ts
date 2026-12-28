// SPDX-License-Identifier: Apache-2.0
import { execFileSync } from 'node:child_process'

interface Entry {
  $: Record<string, string>
}

/** What the plugins make of app.json. CI checks the built apps as well. */
function builtConfig() {
  const output = execFileSync('node_modules/.bin/expo', ['config', '--type', 'introspect', '--json'], {
    encoding: 'utf8',
    env: { ...process.env, EXPO_OFFLINE: '1', NODE_ENV: 'production' },
    stdio: ['ignore', 'pipe', 'ignore'],
  })
  const { android, ios } = JSON.parse(output)._internal.modResults
  return {
    manifest: android.manifest.manifest,
    infoPlist: ios.infoPlist as Record<string, unknown>,
    entitlements: ios.entitlements as Record<string, unknown>,
  }
}

test('asks for the camera and NFC, and never for the location or the microphone', () => {
  const { manifest, infoPlist, entitlements } = builtConfig()
  const permissions = (manifest['uses-permission'] as Entry[])
    .filter(({ $ }) => $['tools:node'] !== 'remove')
    .map(({ $ }) => $['android:name'])
  expect(permissions.toSorted()).toEqual([
    'android.permission.CAMERA',
    'android.permission.INTERNET',
    'android.permission.MODIFY_AUDIO_SETTINGS',
    'android.permission.NFC',
    'android.permission.VIBRATE',
  ])

  const usage = Object.keys(infoPlist).filter((key) => key.endsWith('UsageDescription'))
  // Added for development builds only; the build removes it from release builds.
  expect(usage.toSorted()).toEqual(['NFCReaderUsageDescription', 'NSCameraUsageDescription', 'NSLocalNetworkUsageDescription'])
  expect(infoPlist.UIBackgroundModes).toBeUndefined()
  // The App Store refuses the older format NDEF. Without the ID, an iPhone does not see an NTAG 424 DNA tag.
  expect(entitlements['com.apple.developer.nfc.readersession.formats']).toEqual(['TAG'])
  expect(infoPlist['com.apple.developer.nfc.readersession.iso7816.select-identifiers']).toEqual(['D2760000850101'])
  // Follows the phone into dark mode.
  expect(infoPlist.UIUserInterfaceStyle).toBe('Automatic')
})

test('no web address opens the app, so a tag that is read outside it opens the help page', () => {
  const { manifest, entitlements } = builtConfig()
  const [activity] = manifest.application[0].activity as { 'intent-filter': { action: Entry[]; data?: Entry[] }[] }[]
  const filters = activity['intent-filter']
  const schemes = filters.flatMap(({ data = [] }) => data.map(({ $ }) => $['android:scheme']))
  expect(schemes.toSorted()).toEqual(['exp+kilroy-fleet', 'kilroy-fleet'])
  expect(filters.flatMap(({ action }) => action.map(({ $ }) => $['android:name'])).filter((name) => /nfc/i.test(name))).toEqual([])
  expect(entitlements['com.apple.developer.associated-domains']).toBeUndefined()
})
