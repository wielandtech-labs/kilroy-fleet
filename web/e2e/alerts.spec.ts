// SPDX-License-Identifier: AGPL-3.0-or-later

// Runs last. The server has no mail server here, and its webhook asks for an event that no test
// causes, so nothing is sent.
import { expect, test } from '@playwright/test'
import { admin, checkPage, signIn, sizes } from './helpers.ts'

test('a mechanic chooses emails, and an admin sees the choice', async ({ page }) => {
  test.setTimeout(60_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/alerts')
  await signIn(page, 'mechanic@example.com')
  await expect(page.getByText('This server cannot send emails yet.')).toBeVisible()
  await expect(page.getByRole('columnheader')).toHaveText(['Site', 'Safety-critical defects', 'Holds'])
  await page.getByRole('checkbox', { name: 'Safety-critical defects at' }).first().check()
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('The email alerts are saved.')).toBeVisible()
  await page.reload()
  await expect(page.getByRole('checkbox', { name: 'Safety-critical defects at' }).first()).toBeChecked()
  await checkPage(page, 'alerts-mechanic')

  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Sign in')
  await page.goto('/users')
  await signIn(page, admin)
  await page.getByRole('link', { name: 'Sam the mechanic' }).click()
  await expect(page.getByRole('checkbox', { name: 'Safety-critical defects at' }).first()).toBeChecked()
  await checkPage(page, 'user-alerts')
  await page.setViewportSize(sizes[1])
  await page.getByRole('link', { name: 'Email alerts' }).click()
  await expect(page.getByRole('columnheader')).toHaveCount(4)
  await checkPage(page, 'alerts-admin')
})

test('an admin adds a webhook, reads its log and deletes it', async ({ page }) => {
  test.setTimeout(90_000)
  await page.setViewportSize(sizes[1])
  await page.goto('/webhooks')
  await signIn(page, admin)
  await expect(page.getByText('No webhooks yet')).toBeVisible()
  await checkPage(page, 'webhooks-empty')
  await page.getByRole('button', { name: 'Add a webhook' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Address').fill('https://127.0.0.1/kilroy')
  await dialog.getByLabel('Note added to an inspection').check()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('alert')).toContainText('This address leads to a private network.')
  await checkPage(page, 'webhook-dialog')
  await dialog.getByLabel('Address').fill('https://8.8.8.8/kilroy') // a public address needs no lookup
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByLabel('Secret')).toHaveValue(/^whsec_.{44}$/)
  await checkPage(page, 'webhook-secret')
  await dialog.getByRole('button', { name: 'Close' }).click()
  await checkPage(page, 'webhooks')

  await page.getByRole('link', { name: 'https://8.8.8.8/kilroy' }).click()
  await expect(page.getByText('Nothing sent yet')).toBeVisible()
  const event = { event_type: 'inspection.amended', event_at: '2026-12-28T14:00:00Z' }
  await page.route('**/deliveries*', (route) => route.fulfill({
    json: {
      next_cursor: null,
      items: [
        {
          ...event, id: '1', event_id: '019b5d2e-7c1a-7e52-9a55-3f0c6a1f7d10', status: 'pending',
          attempts: [{ number: 1, at: '2026-12-28T14:00:01Z', error: 'timeout' }, { number: 2, at: '2026-12-28T14:00:27Z', error: 'bad_status', response_status: 503 }],
        },
        {
          ...event, id: '2', event_id: '019b5d2e-7c1a-7e52-9a55-3f0c6a1f7d11', status: 'delivered',
          attempts: [{ number: 1, at: '2026-12-28T14:00:01Z', response_status: 204 }],
        },
      ],
    },
  }))
  await page.getByRole('button', { name: 'Refresh' }).click()
  await expect(page.getByText('answered with 503')).toBeVisible()
  await checkPage(page, 'webhook-log')

  await page.setViewportSize(sizes[1])
  await page.getByRole('link', { name: 'Webhooks' }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('No webhooks yet')).toBeVisible()
})
