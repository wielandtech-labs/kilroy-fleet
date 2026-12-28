// SPDX-License-Identifier: AGPL-3.0-or-later

// Holds a vehicle that has no open defects any more, because defects.spec.ts repaired them.
import { expect, test } from '@playwright/test'
import { checkPage, signIn, sizes } from './helpers.ts'

test('a manager holds a vehicle and releases it, which leaves its defects', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/vehicles')
  await signIn(page, 'manager@example.com')
  await page.getByRole('link', { name: 'T-104' }).click()
  await expect(page.getByText('No holds')).toBeVisible()
  await checkPage(page, 'vehicle')
  const { id } = await (await page.request.get('/api/v1/vehicles')).json().then(({ items }) => items.find((v: { unit_number: string }) => v.unit_number === 'T-104'))
  const report = (severity: string, note: string) => page.request.post('/api/v1/defects', { data: { vehicle_id: id, severity, note } })
  expect((await report('safety', 'Left brake hose leaks')).status()).toBe(201)
  expect((await report('minor', 'Cup holder is broken')).status()).toBe(201)
  await page.getByRole('button', { name: 'Hold vehicle' }).click()
  await page.getByLabel('Reason').fill('Waiting for the insurance inspector')
  await checkPage(page, 'vehicle-hold-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Hold vehicle' }).click()
  await expect(page.getByText('A manager placed a hold: Waiting for the insurance inspector')).toBeVisible()
  await expect(page.getByText('1 safety-critical defect has no signed certification yet.')).toBeVisible()
  await checkPage(page, 'vehicle-held')
  await page.getByRole('button', { name: 'Release hold' }).click()
  await page.getByLabel('Reason').fill('Inspected')
  await checkPage(page, 'vehicle-release-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Release hold' }).click()
  await expect(page.getByText('A manager placed a hold')).toBeHidden()
  await expect(page.getByText('Do not operate', { exact: true })).toBeVisible() // the defect is still there
  await checkPage(page, 'vehicle-released')
})
