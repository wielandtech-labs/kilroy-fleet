// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect } from '@playwright/test'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

test('an admin shortens the retention period after a second look, and places a legal hold', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/retention')
  await signIn(page, admin)
  await expect(page.getByLabel('Keep everything')).toBeChecked()
  await expect(page.getByText('Nothing is due for removal.')).toBeVisible()
  await expect(page.getByText('No legal holds')).toBeVisible()
  await checkPage(page, 'retention-empty')

  // Every record here is from today, so the first count is made up, and the server refuses it.
  await page.route('**/api/v1/retention/preview*', (route) => route.fulfill({
    json: { inspections: 1284, defects: 97, report_reviews: 412, expected_inspections: 1530, photos: 268 },
  }), { times: 1 })
  await page.getByLabel('Remove records after a number of months').check()
  await page.getByLabel('Months', { exact: true }).fill('3')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Enter a whole number from 4 to 600.')).toBeVisible()
  await page.getByLabel('Months', { exact: true }).fill('12')
  await page.getByRole('button', { name: 'Save' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('1,284')).toBeVisible()
  await checkPage(page, 'retention-confirm')
  await dialog.getByRole('button', { name: 'Remove these records' }).click()
  await expect(dialog.getByRole('alert')).toContainText('The number of records changed in the meantime')
  await expect(dialog.getByText('That removes no records now')).toBeVisible()
  await checkPage(page, 'retention-confirm-changed')
  await dialog.getByRole('button', { name: 'Shorten the time' }).click()
  await expect(page.getByText('The retention setting is saved.')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Months', { exact: true })).toHaveValue('12')

  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Place a legal hold' }).click()
  await dialog.getByLabel('Vehicle').selectOption('T-104')
  await dialog.getByLabel('First day').fill('2026-03-01')
  await dialog.getByLabel('Last day').fill('2026-03-31')
  await dialog.getByLabel('Reason').fill('Claim about the accident on March 3')
  await checkPage(page, 'legal-hold-place')
  await dialog.getByRole('button', { name: 'Place a legal hold' }).click()
  await expect(page.getByText('Mar 1, 2026 to Mar 31, 2026')).toBeVisible()
  await checkPage(page, 'retention')

  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Release the legal hold: Claim about the accident on March 3' }).click()
  await dialog.getByLabel('Reason for the release').fill('The claim is settled')
  await checkPage(page, 'legal-hold-release')
  await dialog.getByRole('button', { name: 'Release', exact: true }).click()
  await expect(page.getByText('The claim is settled')).toBeVisible()
  await checkPage(page, 'legal-hold-released')
})

test('after a restore, the page says why removal is paused, and an admin continues it', async ({ page }) => {
  test.setTimeout(120_000)
  // This server was never restored, so the pause is made up. The server's part has its own tests.
  await page.route('**/api/v1/retention', (route) => route.fulfill({
    json: {
      keep_months: 12, restored_backup_at: '2026-12-30T03:15:00Z',
      next_removal: { inspections: 1284, defects: 97, report_reviews: 412, expected_inspections: 1530, photos: 268 },
    },
  }))
  await page.goto('/retention')
  await signIn(page, admin)
  await expect(page.getByRole('heading', { name: 'Removal is paused' })).toBeVisible()
  await checkPage(page, 'retention-paused')
  await page.getByRole('button', { name: 'Continue the removal' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('1,284')).toBeVisible()
  await checkPage(page, 'retention-continue')
  await page.unroute('**/api/v1/retention')
  await dialog.getByRole('button', { name: 'Confirm and continue' }).click()
  await expect(page.getByText('Old records are removed again.')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Removal is paused' })).toBeHidden()
})
