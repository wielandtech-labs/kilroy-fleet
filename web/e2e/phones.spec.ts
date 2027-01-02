// SPDX-License-Identifier: AGPL-3.0-or-later

// Reports as the driver app does, and looks at what managers and admins see. It leaves one phone with stuck work.
import { randomUUID } from 'node:crypto'
import { expect } from '@playwright/test'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

function newId(): string {
  const time = Date.now().toString(16).padStart(12, '0')
  return `${time.slice(0, 8)}-${time.slice(8)}-7${randomUUID().slice(15)}`
}

const hour = 60 * 60_000
const ago = (hours: number) => new Date(Date.now() - hours * hour).toISOString()

test('an admin finds the phones that hold signed work, and takes a lost one off the list', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/phones')
  await signIn(page, admin)
  await expect(page.getByText('No phone has reported yet')).toBeVisible()
  await checkPage(page, 'phones-empty')

  const { user } = await (await page.request.get('/api/v1/session')).json()
  const item = (unit_number: string, hours: number, more: object = {}) =>
    ({ id: newId(), kind: 'inspection', driver_id: user.id, unit_number, signed_at: ago(hours), photo_ids: [], ...more })
  const yardPhone = newId()
  const report = async (id: string, name: string, platform: string, unsent: object[]) => {
    const reply = await page.request.put(`/api/v1/phones/${id}`, {
      data: { name, app_version: '1.4.0', platform, phone_time_at_sync: ago(0), unsent },
    })
    expect(reply.status()).toBe(204)
  }
  await report(yardPhone, 'Yard phone', 'android 36', [
    item('T-104', 50), item('T-9', 3, { photo_ids: [newId()], refusal: 'photo_damaged' }), item('T-104', 1, { kind: 'review' }),
  ])
  await report(newId(), 'Lost phone', 'ios 26.1', [item('T-9', 30)])
  await report(newId(), 'Spare phone', 'android 35', [])

  await page.reload()
  const rows = page.locator('tbody tr')
  await expect(rows).toHaveCount(3)
  const yard = page.getByRole('row', { name: /Yard phone/ })
  await expect(yard).toContainText('Waiting for more than a day')
  await expect(yard).toContainText('A photo is missing or damaged on the phone.')
  await checkPage(page, 'phones')
  await page.setViewportSize(sizes[1])

  await page.getByRole('button', { name: 'Take off the list: Lost phone' }).click()
  await expect(page.getByRole('dialog')).toContainText('1 signed report never reached the server')
  await checkPage(page, 'phones-take-off')
  await page.setViewportSize(sizes[1])
  await page.getByRole('dialog').getByRole('button', { name: 'Take off the list' }).click()
  await expect(rows).toHaveCount(2)

  const crash = await page.request.put(`/api/v1/crash-reports/${newId()}`, {
    data: {
      source: 'app', version: '1.4.0', platform: 'android 36', screen: '/zone', message: "TypeError: Cannot read property 'name' of undefined",
      stack: "TypeError: Cannot read property 'name' of undefined\n    at Zone (index.android.bundle:1:482113)\n    at renderWithHooks (index.android.bundle:1:90211)",
      happened_at: ago(2), phone_time_at_sync: ago(0), phone_id: yardPhone,
    },
  })
  expect(crash.status()).toBe(204)
  await page.evaluate(() => void setTimeout(() => { throw new Error('A bug in the dashboard') }))
  await expect.poll(async () => (await (await page.request.get('/api/v1/crash-reports')).json()).items.length).toBe(2)
  await page.getByRole('link', { name: 'Crash reports' }).click()
  await expect(page.getByRole('row', { name: /A bug in the dashboard/ })).toContainText('Chrome on')
  await page.getByText('Where in the code').last().click()
  await expect(page.getByText('index.android.bundle:1:482113')).toBeVisible()
  await expect(page.getByRole('row', { name: /TypeError/ })).toContainText('Yard phone')
  await checkPage(page, 'crash-reports')
})
