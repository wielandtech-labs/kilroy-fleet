// SPDX-License-Identifier: AGPL-3.0-or-later
import { defineConfig } from '@playwright/test'

// `make test-browser` starts the server that these tests use, and says where it is.
const galleryURL = 'http://localhost:5174'

export default defineConfig({
  testDir: 'e2e',
  outputDir: 'node_modules/.tmp/playwright',
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  use: { screenshot: 'only-on-failure', deviceScaleFactor: process.env.SCREENSHOTS ? 2 : 1 },
  webServer: { command: 'npm run dev -- --port 5174 --strictPort', url: `${galleryURL}/gallery.html` },
  projects: [
    { name: 'accounts', testMatch: 'accounts.setup.ts', use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'dashboard', testMatch: ['dashboard.spec.ts', 'fleet.spec.ts'], dependencies: ['accounts'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'security', testMatch: 'security.spec.ts', use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Uses the vehicles that fleet.spec.ts adds.
    { name: 'tags', testMatch: 'tags.spec.ts', dependencies: ['dashboard'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Adds a vehicle type, which the tests before it do not expect.
    { name: 'templates', testMatch: 'templates.spec.ts', dependencies: ['tags'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'inspections', testMatch: 'inspections.spec.ts', dependencies: ['templates'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Replaces the tag that inspections.spec.ts reports.
    { name: 'tag-problems', testMatch: 'tag-problems.spec.ts', dependencies: ['inspections'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Repairs the defect that inspections.spec.ts reports.
    { name: 'defects', testMatch: 'defects.spec.ts', dependencies: ['tag-problems'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Reports defects that stay, which the tests before it do not expect.
    { name: 'holds', testMatch: 'holds.spec.ts', dependencies: ['defects'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'phones', testMatch: 'phones.spec.ts', dependencies: ['holds'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Counts what the tests before it left.
    { name: 'today', testMatch: 'today.spec.ts', dependencies: ['phones'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'alerts', testMatch: 'alerts.spec.ts', dependencies: ['today'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Adds a user, whom the tests before it do not expect.
    { name: 'sign-in', testMatch: 'sign-in.spec.ts', dependencies: ['alerts'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'retention', testMatch: 'retention.spec.ts', dependencies: ['sign-in'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    // Reads what all the tests before it did.
    { name: 'audit', testMatch: 'audit.spec.ts', dependencies: ['retention'], use: { baseURL: process.env.KILROY_PUBLIC_URL } },
    { name: 'components', testMatch: 'components.spec.ts', use: { baseURL: galleryURL } },
  ],
})
