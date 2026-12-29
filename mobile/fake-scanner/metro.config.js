// SPDX-License-Identifier: Apache-2.0
const path = require('node:path')
const { getDefaultConfig } = require('expo/metro-config')

const real = path.join(__dirname, '../src/walkaround/scanner.tsx')
const fake = path.join(__dirname, 'FakeScanner.tsx')

// Only `make build-android-fake-scanner` uses this file. Every other build bundles without it, and nothing
// in src/ mentions the fake scanner.
const config = getDefaultConfig(path.dirname(__dirname))
config.resolver.resolveRequest = (context, name, platform) => {
  const found = context.resolveRequest(context, name, platform)
  return found.type === 'sourceFile' && found.filePath === real ? { ...found, filePath: fake } : found
}

module.exports = config
