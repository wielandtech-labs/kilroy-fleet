// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test } from '@playwright/test'
import { admin, checkPage, signIn } from './helpers.ts'

test('a sign-in with a work account that fails comes back and says why', async ({ page }) => {
  await page.route('**/api/v1/meta', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ response, json: { ...(await response.json()), work_accounts: true } })
  })
  await page.goto('/defects')
  await checkPage(page, 'sign-in-work-account')
  await page.getByRole('link', { name: 'Sign in with your work account' }).click()
  await expect(page.getByRole('alert')).toHaveText('Signing in with a work account is turned off. Use your email address and password.')
  await expect(page).toHaveURL('/defects')
  await checkPage(page, 'sign-in-problem')
})

test('an admin sees the sign-in settings, and why a provider cannot be used', async ({ page }) => {
  await page.goto('/sign-in-settings')
  await signIn(page, admin)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Sign-in')
  await page.getByLabel('Let people sign in with a work account').check()
  await expect(page.getByLabel('Redirect address')).toHaveValue(/\/api\/v1\/oidc\/callback$/)
  await page.getByLabel('Issuer address').fill('https://localhost:1')
  await page.getByLabel('Client ID').fill('kilroy')
  await page.getByLabel('Client secret').fill('hush')
  await page.getByLabel('Manager').check()
  await page.getByLabel('Emergency admin').selectOption('Dana Reyes')
  await checkPage(page, 'sign-in-settings')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('alert')).toContainText('The provider did not answer as expected.')
})

test('an admin gives a driver a PIN and removes a phone', async ({ page }) => {
  await page.goto('/enroll')
  await signIn(page, admin)
  const phone = await page.request.post('/api/v1/enrolled-phones', { data: { name: 'Yard phone 3' } })
  expect(phone.status()).toBe(201)
  const added = await page.request.post('/api/v1/users', { data: { name: 'Pat Lin', email: 'pat@example.com', roles: ['driver'] } })
  await page.reload()
  await expect(page.getByRole('rowheader', { name: 'Yard phone 3' })).toBeVisible()
  await checkPage(page, 'enroll-admin')
  await page.getByRole('button', { name: 'Remove Yard phone 3' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByText('No phones yet')).toBeVisible()

  await page.goto(`/users/${(await added.json()).id}`)
  await page.getByRole('button', { name: 'Give a PIN' }).click()
  await page.getByLabel('Driver code').fill('pl7')
  await checkPage(page, 'pin-issue')
  await page.getByRole('button', { name: 'Make a PIN' }).click()
  await expect(page.getByLabel('Temporary PIN', { exact: true })).toHaveValue(/^\d{6}$/)
  await expect(page.getByRole('dialog')).toContainText('the driver code PL7')
  await checkPage(page, 'pin-issued')
  await page.getByRole('button', { name: 'Close' }).click()
  await expect(page.getByText('Temporary, not used yet')).toBeVisible()
  await checkPage(page, 'user-sign-in')
})
