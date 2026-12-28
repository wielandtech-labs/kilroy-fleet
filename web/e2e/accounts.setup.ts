// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test } from '@playwright/test'
import { admin, checkPage, password, signIn } from './helpers.ts'

test('an admin sets their password with the link from the command line, then adds people', async ({ page }) => {
  await page.goto(process.env.KILROY_RESET_LINK!)
  await checkPage(page, 'reset-password')
  await page.getByLabel('New password', { exact: true }).fill(password)
  await page.getByLabel('Repeat the new password').fill(password)
  await page.keyboard.press('Enter')
  await expect(page.getByText('Your password is saved.')).toBeVisible()
  await signIn(page, admin)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Welcome, Dana Reyes')

  for (const role of ['manager', 'mechanic', 'driver']) {
    const added = await page.request.post('/api/v1/users', {
      data: { name: `Sam the ${role}`, email: `${role}@example.com`, roles: [role] },
    })
    const { id } = await added.json()
    const link = await page.request.post(`/api/v1/users/${id}/password-reset`)
    const token = new URL((await link.json()).url).hash.replace('#token=', '')
    const reset = await page.request.post('/api/v1/password/reset', { data: { token, new_password: password } })
    expect(reset.status()).toBe(204)
  }

  await page.goto(process.env.KILROY_RESET_LINK!)
  await page.getByLabel('New password', { exact: true }).fill(password)
  await page.getByLabel('Repeat the new password').fill(password)
  await page.keyboard.press('Enter')
  await expect(page.getByRole('alert')).toContainText('This link no longer works.')
})
