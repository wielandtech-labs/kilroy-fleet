// SPDX-License-Identifier: AGPL-3.0-or-later

// These run against the built server alone, with its embedded dashboard and a real database.
import { expect, test } from '@playwright/test'
import { checkPage, signIn, sizes } from './helpers.ts'

test.beforeEach(({ page }) => {
  // This also catches files that the content security policy blocks.
  page.on('console', (message) => {
    if (message.type() === 'error' && !message.text().includes('401')) throw new Error(message.text())
  })
})

const menus = {
  manager: ['Home', 'Inspections', 'Defects', 'Vehicles', 'Tags', 'Vehicle types', 'Templates', 'Sites', 'Connect phones', 'Email alerts'],
  mechanic: ['Home', 'Defects', 'Vehicles', 'Email alerts'],
}

for (const [role, menu] of Object.entries(menus)) {
  test(`a ${role} signs in, sees the menu and signs out`, async ({ page }) => {
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Sign in')
    await checkPage(page, 'sign-in')
    await signIn(page, `${role}@example.com`)
    await expect(page.getByRole('banner').getByRole('link')).toHaveText('Example Freight')
    await page.setViewportSize(sizes[1])
    await expect(page.getByRole('navigation').getByRole('link')).toHaveText(menu)
    await checkPage(page, `home-${role}`)
    await page.getByRole('button', { name: 'Sign out' }).click()
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Sign in')
  })
}

test('a driver is sent to the app', async ({ page }) => {
  await page.goto('/')
  await signIn(page, 'driver@example.com')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Use the driver app')
  await expect(page.getByRole('navigation')).toHaveCount(0)
  await checkPage(page, 'driver')
})

test('a deep link works before sign-in and after a reload', async ({ page }) => {
  const response = await page.goto('/some/deep/link')
  expect(response?.status()).toBe(200)
  await signIn(page, 'manager@example.com')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Page not found')
  await page.reload()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Page not found')
  await expect(page).toHaveURL('/some/deep/link')
  await checkPage(page, 'not-found')
})

test('the frame works by keyboard on a phone', async ({ page }) => {
  await page.setViewportSize(sizes[0])
  await page.goto('/')
  await signIn(page, 'manager@example.com')
  await page.reload()
  await expect(page.getByRole('button', { name: 'Menu' })).toBeVisible()

  await page.keyboard.press('Tab')
  await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('main')).toBeFocused()

  await page.getByRole('button', { name: 'Menu' }).focus()
  await expect(page.getByRole('navigation')).toBeHidden()
  await page.keyboard.press('Enter')
  await page.keyboard.press('Tab')
  await expect(page.getByRole('link', { name: 'Home' })).toBeFocused()
  await checkPage(page, 'menu-open')
})
