// SPDX-License-Identifier: AGPL-3.0-or-later

// Repairs the defect that inspections.spec.ts reports, on a phone.
import { expect, test, type Page } from '@playwright/test'
import { admin, checkPage, password, signIn } from './helpers.ts'

const phone = { width: 390, height: 844 }
const name = 'T-104, Lights (Front)'

/** A photo as large as phones take them, larger than the server allows. */
async function phonePhoto(page: Page): Promise<Buffer> {
  const base64 = await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 3024
    canvas.height = 4032
    const context = canvas.getContext('2d')!
    context.fillStyle = '#7a8695'
    context.fillRect(0, 0, 3024, 4032)
    context.fillStyle = '#fdebc8'
    context.fillRect(600, 900, 1800, 1500)
    return canvas.toDataURL('image/png').split(',')[1]
  })
  return Buffer.from(base64, 'base64')
}

/** Presses Tab until the control has the focus, as someone without a mouse does. */
async function tabTo(page: Page, role: 'button' | 'link' | 'radio' | 'textbox', label: string) {
  const control = page.getByRole(role, { name: label, exact: true })
  for (let i = 0; i < 60; i++) {
    if (await control.evaluate((element) => element === document.activeElement)) return
    await page.keyboard.press('Tab')
  }
  throw new Error(`Tab does not reach ${label}`)
}

test('a mechanic takes a defect from open to resolved on a phone', async ({ browser }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  const context = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL, viewport: phone })
  let page = await context.newPage()
  await page.goto('/defects')
  await signIn(page, 'mechanic@example.com')
  await expect(page.getByRole('link', { name })).toBeVisible()
  await expect(page.getByText('Left low beam is out')).toBeVisible()
  await checkPage(page, 'defects')
  await page.setViewportSize(phone)

  await page.getByRole('link', { name }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(name)
  await expect(page.getByText('Only people whom an admin gave the permission to certify repairs can do that.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Certify' })).toHaveCount(0)

  await page.getByRole('button', { name: 'Assign to me' }).click()
  await page.getByRole('button', { name: 'Start work' }).click()
  await page.getByRole('button', { name: 'Pause to wait for parts' }).click()
  await page.getByRole('button', { name: 'Resume work' }).click()
  await expect(page.getByText('In progress', { exact: true })).toBeVisible()

  await page.getByLabel('Work done').fill('Replaced the left low beam bulb')
  await page.getByRole('button', { name: 'Add a part' }).click()
  await page.getByLabel('Part 1', { exact: true }).fill('H11 bulb')
  await page.getByLabel('Labor hours').fill('0.5')
  await page.getByLabel('Add photos').setInputFiles({ name: 'bulb.png', mimeType: 'image/png', buffer: await phonePhoto(page) })
  await expect(page.getByRole('img', { name: 'Photo 1' })).toBeVisible()

  // The page is closed by accident.
  const address = page.url()
  await page.close()
  page = await context.newPage()
  await page.goto(address)
  await expect(page.getByLabel('Work done')).toHaveValue('Replaced the left low beam bulb')
  await expect(page.getByLabel('Part 1', { exact: true })).toHaveValue('H11 bulb')
  await expect(page.getByLabel('Labor hours')).toHaveValue('0.5')
  await expect(page.getByRole('img', { name: 'Photo 1' })).toBeVisible()
  await page.getByLabel('Meter reading').fill('184,230')
  await page.getByRole('button', { name: 'Record work' }).click()
  await expect(page.getByText('without commas')).toBeVisible()
  await checkPage(page, 'defect')
  await page.setViewportSize(phone)
  await page.getByLabel('Meter reading').fill('184230')
  await page.getByRole('button', { name: 'Record work' }).click()
  await expect(page.getByText('Meter reading: 184,230 mi')).toBeVisible()
  await expect(page.getByLabel('Work done')).toHaveValue('')
  const photo = page.getByRole('img', { name: 'Photo of the work, 1 of 1' })
  await photo.scrollIntoViewIfNeeded()
  await expect.poll(() => photo.evaluate((img: HTMLImageElement) => [img.naturalWidth, img.naturalHeight])).toEqual([1536, 2048])

  // An admin allows it now.
  const office = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL })
  const desk = await office.newPage()
  await desk.goto('/')
  await signIn(desk, admin)
  const { items: users } = await (await desk.request.get('/api/v1/users')).json()
  const mechanic = users.find((user: { email: string }) => user.email === 'mechanic@example.com')
  const { id, name: person, email, roles } = mechanic
  const allowed = await desk.request.patch(`/api/v1/users/${id}`, { data: { name: person, email, roles, permissions: ['certify_repairs'] } })
  expect(allowed.status()).toBe(200)
  await office.close()

  // As if the mechanic had signed in long ago.
  await page.route('**/certifications', (route) => route.fulfill({
    status: 403, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Enter your password again', status: 403, code: 'confirmation_needed' }),
  }), { times: 1 })
  await page.reload()
  await page.getByRole('button', { name: 'Certify' }).click()
  await page.getByLabel('The defect is repaired').check()
  await expect(page.getByText('I certify that the defect described in this record has been repaired.')).toBeVisible()
  await page.getByRole('button', { name: 'Sign', exact: true }).click()
  await expect(page.getByLabel('Your password')).toBeFocused()
  await checkPage(page, 'defect-certify-dialog')
  await page.setViewportSize(phone)
  await page.getByLabel('Your password').fill(password)
  await page.getByRole('button', { name: 'Sign', exact: true }).click()

  await expect(page.getByRole('heading', { name: 'Certification' })).toBeFocused()
  await expect(page.getByText('Resolved', { exact: true })).toBeVisible()
  await expect(page.getByText('Sam the mechanic certified the defect, which resolved it.')).toBeVisible()
  await checkPage(page, 'defect-resolved')
  await page.setViewportSize(phone)
  await page.getByRole('link', { name: 'All defects' }).click()
  await expect(page.getByText('No defects to work on')).toBeVisible()
  await checkPage(page, 'defects-empty')
  await context.close()
})

test('a repair works by keyboard alone, next to the earlier defects of the component', async ({ page }) => {
  await page.setViewportSize(phone)
  await page.goto('/defects')
  await signIn(page, admin)
  const { items: [resolved] } = await (await page.request.get('/api/v1/defects?status=resolved')).json()
  const added = await page.request.post('/api/v1/defects', {
    data: { vehicle_id: resolved.vehicle_id, component_id: resolved.component_id, severity: 'safety', note: 'Left low beam is out again' },
  })
  expect(added.status()).toBe(201)
  await page.getByRole('button', { name: 'Sign out' }).click()

  await signIn(page, 'mechanic@example.com')
  await page.goto('/defects')
  await tabTo(page, 'link', name)
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { name: 'Earlier defects on the same component' })).toBeVisible()
  await expect(page.getByText('Left low beam is out', { exact: true })).toBeVisible()

  await tabTo(page, 'button', 'Start work')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('button', { name: 'Pause to wait for parts' })).toBeFocused()
  await tabTo(page, 'textbox', 'Work done')
  await page.keyboard.type('Cleaned the socket')
  await tabTo(page, 'button', 'Add a part')
  await page.keyboard.press('Enter')
  await expect(page.getByLabel('Part 1', { exact: true })).toBeFocused()
  await tabTo(page, 'button', 'Remove part 1')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('button', { name: 'Add a part' })).toBeFocused()
  await tabTo(page, 'button', 'Record work')
  await page.keyboard.press('Enter')
  await expect(page.getByText('Sam the mechanic recorded work.')).toBeVisible()

  await tabTo(page, 'button', 'Certify')
  await page.keyboard.press('Enter')
  await tabTo(page, 'radio', 'The defect is repaired')
  await page.keyboard.press('Space')
  await page.keyboard.press('ArrowDown')
  await expect(page.getByText('I certify that repair of the defect described in this record is unnecessary, for the reason I gave.')).toBeVisible()
  await tabTo(page, 'textbox', 'Why no repair is needed')
  await page.keyboard.type('Only dirt in the socket')
  await tabTo(page, 'button', 'Sign')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { name: 'Certification' })).toBeFocused()
  await expect(page.getByText('Only dirt in the socket')).toBeVisible()
})
