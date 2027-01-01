// SPDX-License-Identifier: AGPL-3.0-or-later

// Uses each shared component by keyboard alone, in the gallery that `npm run dev` serves.
import { expect } from '@playwright/test'
import { checkPage, sizes, test } from './helpers.ts'

test.beforeEach(async ({ page }) => {
  await page.goto('/gallery.html')
  await expect(page.getByRole('table')).toBeVisible()
})

test('every component passes the accessibility check at both widths', async ({ page }) => {
  await checkPage(page, 'components')
})

test('table: scrolls and pages', async ({ page }) => {
  await page.setViewportSize(sizes[0])
  const table = page.getByRole('region', { name: 'Units' })
  await page.getByRole('button', { name: 'Clear filters' }).focus()
  await page.keyboard.press('Tab')
  await expect(table).toBeFocused()
  await page.keyboard.press('ArrowRight')
  await expect.poll(() => table.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0)

  await page.keyboard.press('Tab')
  await page.keyboard.press('Tab')
  const next = page.getByRole('button', { name: 'Next' })
  await expect(next).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByText('Page 2')).toBeVisible()
  await expect(page.getByRole('rowheader', { name: 'T-110' })).toBeVisible() // Next waits for this
  await page.keyboard.press('Enter')
  await expect(page.getByRole('rowheader')).toHaveText(['T-120', 'T-121', 'T-122', 'T-123', 'T-124'])
  await expect(next).toBeFocused() // although this is the last page
  await page.keyboard.press('Shift+Tab')
  await page.keyboard.press('Enter')
  await expect(page.getByText('Page 2')).toBeVisible()
})

test('filters: search, choose and clear', async ({ page }) => {
  await page.keyboard.press('Tab')
  await expect(page.getByLabel('Unit number')).toBeFocused()
  await page.keyboard.type('T-10')
  await expect(page).toHaveURL(/q=T-10/)
  await page.keyboard.press('Tab')
  await expect(page.getByLabel('Status')).toBeFocused()
  await page.keyboard.type('do_not')
  await expect(page.getByRole('rowheader')).toHaveText(['T-102', 'T-105', 'T-108'])
  await page.reload()
  await expect(page.getByRole('rowheader')).toHaveCount(3)
  await page.getByRole('button', { name: 'Clear filters' }).focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('rowheader')).toHaveCount(10)
})

test('dialog, form and notification', async ({ page }) => {
  const opener = page.getByRole('button', { name: 'Add a unit' })
  const dialog = page.getByRole('dialog', { name: 'Add a unit' })
  await opener.focus()
  await page.keyboard.press('Enter')
  await expect(dialog).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(opener).toBeFocused()

  await page.keyboard.press('Enter')
  await page.getByLabel('Notes').focus()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Space')
  await expect(page.getByLabel('Spare unit')).toBeChecked()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter') // Save, with fields missing
  await expect(dialog.getByText('Fill in this field.')).toHaveCount(2)
  await expect(dialog.getByLabel('Unit number')).toBeFocused()
  await checkPage(page, 'dialog')

  await page.keyboard.type('T-200')
  await page.keyboard.press('Tab')
  await page.keyboard.type('North')
  await dialog.getByLabel('Unit number').focus()
  await page.keyboard.press('Enter')
  await expect(dialog).toBeHidden()
  await expect(page.getByText('The unit was added.')).toBeVisible()
  await checkPage(page, 'notification')

  const dismiss = page.getByRole('button', { name: 'Dismiss' })
  await dismiss.focus()
  await page.keyboard.press('Enter')
  await expect(page.getByText('The unit was added.')).toBeHidden()
})
