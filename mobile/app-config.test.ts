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
  return { manifest: android.manifest.manifest, infoPlist: ios.infoPlist as Record<string, unknown> }
}

test('asks for the camera, and never for the location or the microphone', () => {
  const { manifest, infoPlist } = builtConfig()
  const permissions = (manifest['uses-permission'] as Entry[])
    .filter(({ $ }) => $['tools:node'] !== 'remove')
    .map(({ $ }) => $['android:name'])
  expect(permissions.toSorted()).toEqual(['android.permission.CAMERA', 'android.permission.INTERNET'])

  const usage = Object.keys(infoPlist).filter((key) => key.endsWith('UsageDescription'))
  // Added for development builds only; the build removes it from release builds.
  expect(usage.toSorted()).toEqual(['NSCameraUsageDescription', 'NSLocalNetworkUsageDescription'])
  expect(infoPlist.UIBackgroundModes).toBeUndefined()
  // Follows the phone into dark mode.
  expect(infoPlist.UIUserInterfaceStyle).toBe('Automatic')
})
