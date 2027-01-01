// SPDX-License-Identifier: AGPL-3.0-or-later

// Looks up who did what the tests before it did.
import { expect, test, type Page } from '@playwright/test'
import { admin, checkPage, signIn, sizes } from './helpers.ts'

const row = (page: Page, text: string | RegExp) => page.getByRole('row').filter({ hasText: text })

test('an admin finds who gave a PIN, changed a role and lowered a severity', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/')
  await signIn(page, admin)
  await page.getByRole('link', { name: 'Audit log' }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Audit log')
  await expect(row(page, 'Released a legal hold')).toContainText('The claim is settled')
  await checkPage(page, 'audit-log')
  await page.setViewportSize(sizes[1])

  const action = page.getByLabel('What they did')
  await action.selectOption('Gave a driver a PIN')
  const given = row(page, 'User, Pat Lin').filter({ hasText: 'Gave a driver a PIN' })
  await expect(given).toContainText('Dana Reyes')
  await expect(given).toContainText('Driver code: PL7')

  await action.selectOption('Changed the severity of a defect')
  const lowered = row(page, 'from Safety-critical to Minor')
  await expect(lowered).toContainText('Defect, T-104')
  await expect(lowered).toContainText('Reason: Only the high beam is out')
  await checkPage(page, 'audit-log-severity')
  await page.setViewportSize(sizes[1])
  const manager = (await lowered.getByRole('cell').first().textContent())!
  await page.getByLabel('Who', { exact: true }).selectOption(manager)
  await expect(page.getByRole('row')).toHaveCount(2)

  await lowered.getByRole('link', { name: 'Show only this: Defect, T-104' }).click()
  await expect(action).toHaveValue('')
  await expect(row(page, 'Recorded work on a defect')).toContainText('Sam the mechanic')
  await expect(row(page, 'Certified a defect').first()).toContainText('Kind: Repaired')
  await page.goBack()
  await expect(page.getByRole('row')).toHaveCount(2)

  await page.getByRole('button', { name: 'Clear filters' }).click()
  await action.selectOption('Changed a user')
  await page.getByLabel('Record').selectOption('User, Sam the mechanic')
  await expect(row(page, 'Can certify repairs: from No to Yes')).toContainText('Dana Reyes')
  const patched = await page.request.get('/api/v1/users')
  const pat = (await patched.json()).items.find(({ email }: { email: string }) => email === 'pat@example.com')
  expect((await page.request.patch(`/api/v1/users/${pat.id}`, { data: { roles: ['driver', 'manager'] } })).status()).toBe(200)
  await page.goto(`/audit-log?record=${pat.id}`)
  await expect(row(page, 'Roles: from Driver to Driver, Manager')).toContainText('Dana Reyes')
})

test('every entry of the other tests has words for all that it holds', async ({ page }) => {
  await page.goto('/audit-log')
  await signIn(page, admin)
  const next = page.getByRole('button', { name: 'Next' })
  for (let number = 1; ; number++) {
    await expect(page.getByText(`Page ${number}`, { exact: true })).toBeVisible()
    await expect(page.locator('section.table')).toHaveAttribute('aria-busy', 'false')
    const text = (await page.getByRole('table').innerText())
    expect(text).not.toMatch(/This page cannot show|undefined|\[object|audit\.|Unknown/)
    if (await next.getAttribute('aria-disabled') === 'true') {
      expect(number).toBeGreaterThan(1)
      expect(text).toContain('Set up the organization')
      break
    }
    await next.click()
  }
})

test('a manager cannot open the audit log', async ({ page }) => {
  await page.goto('/audit-log')
  await signIn(page, 'manager@example.com')
  await expect(page.getByRole('link', { name: 'Audit log' })).toHaveCount(0)
  await expect(page.getByRole('table')).toHaveCount(0)
  expect((await page.request.get('/api/v1/audit-log')).status()).toBe(403)
})
