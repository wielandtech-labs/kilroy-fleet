// SPDX-License-Identifier: AGPL-3.0-or-later

// Uses what the tests before it left: inspections of today, and a vehicle with open defects.
import { expect } from '@playwright/test'
import { checkPage, signIn, sizes, test } from './helpers.ts'

test('a manager opens the list behind each number, and it is as long as the number says', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/')
  await signIn(page, 'manager@example.com')
  const numbers = page.getByRole('main').getByRole('listitem').getByRole('link')
  await expect(numbers).toHaveCount(7)
  await checkPage(page, 'today')
  await page.setViewportSize(sizes[1])

  const texts = await numbers.allTextContents()
  const counts = texts.map((text) => parseInt(text, 10))
  // Do not operate, safety-critical defects, inspections with a rejected zone, and phones. No inspection
  // can be missed or late yet, because schedules start tomorrow.
  expect([counts[0], counts[1]]).toEqual([0, 0])
  for (const count of [counts[2], counts[3], counts[5], counts[6]]) expect(count).toBeGreaterThan(0)

  for (const [i, count] of counts.entries()) {
    await numbers.nth(i).click()
    await expect(page.getByRole('search')).toBeVisible()
    const rows = page.locator('tbody tr, .queue > li')
    await expect(count > 0 ? rows.first() : page.getByText('Nothing matches these filters.'), texts[i]).toBeVisible()
    await expect(rows, texts[i]).toHaveCount(count)
    await page.goBack()
    await expect(numbers).toHaveCount(7)
  }

  await page.route('**/api/v1/today*', async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    await route.fulfill({ response, json: Object.fromEntries(Object.entries(body).map(([name, value]) => [name, typeof value === 'number' ? 0 : value])) })
  })
  await page.reload()
  await expect(page.getByText('Nothing to follow up on this page')).toBeVisible()
  await checkPage(page, 'today-empty')
})
