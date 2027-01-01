// SPDX-License-Identifier: AGPL-3.0-or-later

// Holds a vehicle that has no open defects any more, because defects.spec.ts repaired them.
import { readFile } from 'node:fs/promises'
import { expect } from '@playwright/test'
import { checkPage, signIn, sizes, test } from './helpers.ts'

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

// It uses the two defects that the test above reported.
test('a manager assigns several defects at once, and the vehicle shows its history', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/defects')
  await signIn(page, 'manager@example.com')
  await expect(page.getByRole('link', { name: 'Pending (2)' })).toBeVisible()
  await expect(page.locator('.queue > li')).toHaveCount(2)
  await page.getByLabel('Select T-104: Cup holder is broken').check() // not the link that covers the card
  await expect(page.getByRole('button', { name: 'Assign 1 defect' })).toBeVisible()
  await page.getByLabel('Select all on this page').check()
  await page.getByLabel('Assign the selected to').selectOption('Sam the mechanic')
  await checkPage(page, 'defects-assign')
  await page.getByRole('button', { name: 'Assign 2 defects' }).click()
  await expect(page.getByText('2 defects are assigned to Sam the mechanic.')).toBeVisible()
  await expect(page.locator('.queue').getByText('Assigned to Sam the mechanic')).toHaveCount(2)
  await page.getByLabel('Severity').selectOption('Safety-critical')
  await expect(page.getByRole('link', { name: 'Pending (1)' })).toBeVisible()
  await expect(page.locator('.queue > li')).toHaveCount(1)

  await page.getByRole('link', { name: 'T-104' }).click()
  await page.getByRole('link', { name: 'Open the vehicle' }).click()
  await expect(page.getByRole('region', { name: 'Repair history' }).getByText('Sam the mechanic').first()).toBeVisible()
  await expect(page.getByRole('region', { name: 'Inspection history' }).getByRole('link').first()).toBeVisible()
  await checkPage(page, 'vehicle-history')
})

test('a manager exports the inspections of a vehicle as a PDF and as a CSV file', async ({ page, browser }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/vehicles')
  await signIn(page, 'manager@example.com')
  await page.getByRole('link', { name: 'T-104' }).click()
  await expect(page.getByText('No exports')).toBeVisible()
  const start = async (format: string, name?: string) => {
    await page.getByRole('button', { name: 'Export inspections' }).click()
    await page.getByRole('dialog').getByLabel(format).check()
    if (name) await checkPage(page, name)
    await page.getByRole('dialog').getByRole('button', { name: 'Export inspections' }).click()
    await expect(page.getByRole('dialog')).toBeHidden()
  }
  const save = async (link: string) => {
    const download = page.waitForEvent('download')
    await page.getByRole('link', { name: link }).click()
    return { name: (await download).suggestedFilename(), content: await readFile(await (await download).path()) }
  }
  await start('PDF', 'vehicle-export-dialog')
  await start('CSV')
  const pdf = await save('Download PDF') // once the server has made it
  expect(pdf.name).toMatch(/^Inspections T-104 .*\.pdf$/)
  expect(pdf.content.subarray(0, 5).toString()).toBe('%PDF-')
  const csv = await save('Download CSV')
  expect(csv.name).toMatch(/\.csv$/)
  expect(csv.content.toString()).toContain('Left low beam is out')
  await checkPage(page, 'vehicle-exports')

  // The link alone is not enough.
  const address = new URL((await page.getByRole('link', { name: 'Download PDF' }).getAttribute('href'))!, page.url()).href
  const stranger = await browser.newContext()
  expect((await stranger.request.get(address)).status()).toBe(401)
  await stranger.close()
})
