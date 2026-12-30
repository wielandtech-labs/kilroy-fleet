// SPDX-License-Identifier: AGPL-3.0-or-later

// Deals with the tag that inspections.spec.ts reports as unreadable, on the rear of T-104.
import { createHash } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { admin, checkPage, signIn, sizes } from './helpers.ts'

test('a reported tag is on the list until it is replaced', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/tags')
  await signIn(page, admin)
  await page.getByRole('link', { name: 'Tag problems' }).click()
  await expect(page.getByRole('link', { name: 'To repair (1)' })).toBeVisible()
  const row = page.getByRole('row', { name: /T-104/ })
  await expect(row).toContainText('Tag unreadable')
  await expect(row).toContainText('Less than a day ago')

  // The driver's photo arrives after the report.
  const image = page.getByRole('img', { name: 'Photo of the tag of T-104, Rear and coupling, 1 of 1' })
  await expect(page.getByText('Photo of the tag of T-104, Rear and coupling, 1 of 1: not here.')).toBeVisible()
  const { items: [task] } = await (await page.request.get('/api/v1/tag-repair-tasks')).json()
  const base64 = await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 240
    const context = canvas.getContext('2d')!
    context.fillStyle = '#7a8695'
    context.fillRect(0, 0, 240, 240)
    context.fillStyle = '#fdebc8'
    context.fillRect(70, 80, 90, 60)
    return canvas.toDataURL('image/jpeg').split(',')[1]
  })
  const data = Buffer.from(base64, 'base64')
  const sha256 = createHash('sha256').update(data).digest('hex')
  const uploaded = await page.request.put(`/api/v1/photos/${task.photo_ids[0]}?sha256=${sha256}`, { data, headers: { 'Content-Type': 'image/jpeg' } })
  expect(uploaded.status()).toBe(204)
  await page.reload()
  await expect.poll(() => image.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(240)
  await checkPage(page, 'tag-problems')

  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Close the task for T-104, Rear and coupling' }).click()
  await checkPage(page, 'tag-problems-close-dialog')
  await page.keyboard.press('Escape')

  await page.getByRole('link', { name: 'Unverified zones' }).click()
  await expect(page.getByRole('row', { name: /T-104/ })).toContainText('25%') // 1 of 4 zones
  await checkPage(page, 'tag-problems-unverified')

  await page.getByRole('link', { name: 'To repair (1)' }).click()
  await page.getByRole('button', { name: 'Replace the tag of T-104, Rear and coupling' }).click()
  await page.getByLabel('Reason').fill('Cracked')
  await page.getByRole('dialog').getByRole('button', { name: 'Replace' }).click()
  await expect(page.getByText('No tags to repair')).toBeVisible()
  await checkPage(page, 'tag-problems-empty')
})
