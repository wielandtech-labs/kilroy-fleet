// SPDX-License-Identifier: AGPL-3.0-or-later

// Repairs the defect that inspections.spec.ts reports, on a phone.
import { expect, test, type Page } from '@playwright/test'
import { admin, checkPage, password, signIn, sizes } from './helpers.ts'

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
  await page.getByRole('link', { name: 'Fixed (1)' }).click()
  await expect(page.getByText(/^Certified by Sam the mechanic, /)).toBeVisible()
  await expect(page.getByText('I certify that the defect described in this record has been repaired.')).toBeVisible()
  await checkPage(page, 'defects-fixed')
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

test('a manager reopens a defect, lowers its severity and comments, and a mechanic can only raise it', async ({ browser }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  const office = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL, viewport: sizes[1] })
  let page = await office.newPage()
  await page.goto('/defects?status=resolved')
  await signIn(page, 'manager@example.com')
  await page.getByRole('link', { name }).last().click() // the repaired one, which was reported first
  await expect(page.getByRole('button', { name: 'Lower severity' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Reopen' }).click()
  await page.getByLabel('Why it is reopened').fill('The light went out again')
  await page.getByLabel('Why it is reopened').blur()

  // The page is closed by accident.
  const address = page.url()
  await page.close()
  page = await office.newPage()
  await page.goto(address)
  await page.getByRole('button', { name: 'Reopen' }).click()
  await expect(page.getByLabel('Why it is reopened')).toHaveValue('The light went out again')
  await checkPage(page, 'defect-reopen-dialog')
  await page.getByRole('button', { name: 'Reopen defect' }).click()
  await expect(page.getByRole('heading', { name: 'Progress' })).toBeFocused()
  await expect(page.getByText('The defect was reopened after this, so it no longer counts.')).toBeVisible()
  await expect(page.getByText('I certify that the defect described in this record has been repaired.')).toBeVisible()

  const floor = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL, viewport: phone })
  const shop = await floor.newPage()
  await shop.goto(address)
  await signIn(shop, 'mechanic@example.com')
  await expect(shop.getByRole('button', { name: 'Start work' })).toBeVisible()
  await expect(shop.getByRole('button', { name: /severity/ })).toHaveCount(0)

  await page.getByRole('button', { name: 'Lower severity' }).click()
  await page.getByLabel('Why it is not safety-critical').fill('Only the high beam is out')
  await checkPage(page, 'defect-lower-dialog')
  await page.getByRole('button', { name: 'Lower to minor' }).click()
  await expect(page.getByText('changed the severity to “Minor”.')).toBeVisible()
  await page.getByLabel('Comment').fill('The dealer has the bulbs')
  await page.reload()
  await expect(page.getByLabel('Comment')).toHaveValue('The dealer has the bulbs')
  await page.getByRole('button', { name: 'Add comment' }).click()
  await expect(page.getByText('commented.')).toBeVisible()
  await expect(page.getByLabel('Comment')).toHaveValue('')
  await checkPage(page, 'defect-reopened')
  await page.goto('/defects')
  await expect(page.getByRole('link', { name: 'Pending (1)' })).toBeVisible()
  await expect(page.getByText('The defect was reopened after this, so it no longer counts.')).toBeVisible()
  await checkPage(page, 'defects-reopened')
  await office.close()

  await shop.reload()
  await shop.getByRole('button', { name: 'Raise severity' }).click()
  await checkPage(shop, 'defect-raise-dialog')
  await shop.setViewportSize(phone)
  await shop.getByRole('button', { name: 'Raise to safety-critical' }).click()
  await expect(shop.getByText('Sam the mechanic changed the severity to “Safety-critical”.')).toBeVisible()
  await expect(shop.getByRole('button', { name: /severity/ })).toHaveCount(0)

  // Other tests expect a vehicle without open defects.
  await shop.getByRole('button', { name: 'Certify' }).click()
  await shop.getByLabel('The defect is repaired').check()
  await shop.getByRole('button', { name: 'Sign', exact: true }).click()
  await expect(shop.getByText('Resolved', { exact: true })).toBeVisible()
  await floor.close()
})
