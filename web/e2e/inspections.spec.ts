// SPDX-License-Identifier: AGPL-3.0-or-later

// Inspects the truck that tags.spec.ts tagged, as the driver app will, and looks at the result.
import { createHash, randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { expect, type Page } from '@playwright/test'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

/** A UUIDv7, which is what phones use for their records. */
function newId(): string {
  const time = Date.now().toString(16).padStart(12, '0')
  return `${time.slice(0, 8)}-${time.slice(8)}-7${randomUUID().slice(15)}`
}

/** Makes a photo in the browser and uploads it. */
async function uploadPhoto(page: Page, id: string) {
  const base64 = await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 320
    canvas.height = 240
    const context = canvas.getContext('2d')!
    context.fillStyle = '#7a8695'
    context.fillRect(0, 0, 320, 240)
    context.fillStyle = '#fdebc8'
    context.fillRect(60, 80, 90, 60)
    return canvas.toDataURL('image/jpeg').split(',')[1]
  })
  const data = Buffer.from(base64, 'base64')
  const sha256 = createHash('sha256').update(data).digest('hex')
  const reply = await page.request.put(`/api/v1/photos/${id}?sha256=${sha256}`, { data, headers: { 'Content-Type': 'image/jpeg' } })
  expect(reply.status()).toBe(204)
}

test('a manager finds an inspection and sees why it was not verified', async ({ page, browser }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/inspections')
  await signIn(page, admin)
  await expect(page.getByText('No inspections yet')).toBeVisible()
  await checkPage(page, 'inspections-empty')

  const get = async (path: string) => (await page.request.get(`/api/v1/${path}`)).json()
  const { user } = await get('session')
  const truck = (await get('vehicles')).items.find((vehicle: { unit_number: string }) => vehicle.unit_number === 'T-104')
  const { items: [latest] } = await get(`template-versions?vehicle_type_id=${truck.type_id}&inspection_type=post_trip`)
  const version = await get(`template-versions/${latest.id}`)
  const zones = (await get('vehicle-zones')).items.find(({ vehicle_id }: { vehicle_id: string }) => vehicle_id === truck.id).zones
  const address = (name: string) => `${process.env.KILROY_PUBLIC_URL}/t/${zones.find((zone: { name: string }) => zone.name === name).tag.public_id}`

  // The phone's clock is 10 minutes behind. The scans are only just made, because the tags got to
  // their zones during this test run.
  const phoneTime = () => new Date(Date.now() - 10 * 60_000).toISOString()
  const [front, rear] = version.zones
  const submit = async (scans: object[], defect?: object) => {
    const id = newId()
    const answers = version.zones.flatMap((zone: { components: { id: string }[] }) => zone.components).map((component: { id: string }, i: number) => ({
      id: newId(), component_id: component.id, ...(defect && i === 0 ? { result: 'defect', defect } : { result: 'ok' }),
    }))
    const record = {
      id, walkaround_id: newId(), vehicle_id: truck.id, template_version_id: version.id, answers,
      scans: scans.map((scan) => ({ id: newId(), phone_time: phoneTime(), photo_ids: [], ...scan })),
      signature: { id: newId(), signer_id: user.id, signed_at: phoneTime(), statement: 'I inspected this vehicle as recorded above.' },
    }
    const reply = await page.request.put(`/api/v1/inspections/${id}`, { data: { record, phone_time_at_sync: phoneTime() } })
    expect(reply.status(), await reply.text()).toBe(200)
    return id
  }
  const [arrived, missing] = [newId(), newId()]
  await uploadPhoto(page, arrived)
  await submit([{ zone_id: front.id, method: 'qr', raw: address('Front') }, { zone_id: rear.id, method: 'qr', raw: address('Rear and coupling') }])
  const id = await submit(
    [
      { zone_id: front.id, method: 'qr', raw: address('Rear and coupling') },
      { zone_id: rear.id, method: 'none', reason: 'tag_unreadable', photo_ids: [missing] },
    ],
    { id: newId(), note: 'Left low beam is out', photo_ids: [arrived] },
  )
  const amended = await page.request.post(`/api/v1/inspections/${id}/amendments`, { data: { text: 'It was the right low beam.' } })
  expect(amended.status()).toBe(201)

  // No inspection can be missed yet, because schedules start tomorrow. So make one up.
  await page.route('**/api/v1/inspection-log*', async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    const missed = { ...body.items.at(-1), id: newId(), result: 'missed', at: new Date(Date.now() - 86_400_000).toISOString() }
    delete missed.driver_id
    delete missed.verification_level
    await route.fulfill({ response, json: { ...body, items: [...body.items, missed] } })
  })
  await page.reload()
  await expect(page.getByRole('row')).toHaveCount(4)
  await expect(page.getByRole('row').nth(3)).toContainText('Missed')
  await checkPage(page, 'inspections')
  await page.unroute('**/api/v1/inspection-log*')

  await page.setViewportSize(sizes[1])
  await page.getByLabel('Vehicle', { exact: true }).selectOption('T-104')
  await page.getByLabel('Verification').selectOption('Rejected')
  await expect(page.getByRole('row')).toHaveCount(2)
  await expect(page.getByRole('row').nth(1)).toContainText('Defects reported')

  // A date is typed one digit at a time.
  const from = page.getByLabel('From day')
  await from.focus()
  await page.keyboard.type('12202026', { delay: 50 })
  await expect(from).toHaveValue('2026-12-20')
  await expect(page).toHaveURL(/from=2026-12-20/)
  await from.blur()
  await from.focus()
  await page.keyboard.type('12212026', { delay: 50 })
  await expect(page).toHaveURL(/from=2026-12-21/)
  await expect(page.getByRole('row')).toHaveCount(2)
  await page.keyboard.press('Backspace')
  await from.blur()
  await expect(page).not.toHaveURL(/from=/)

  // The address is all that someone else needs.
  const context = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL, viewport: sizes[1] })
  const manager = await context.newPage()
  await manager.goto(page.url())
  await signIn(manager, 'manager@example.com')
  await expect(manager.getByRole('row')).toHaveText(await page.getByRole('row').allTextContents())
  await expect(manager.getByLabel('Verification')).toHaveValue('rejected')
  await manager.getByRole('row').nth(1).getByRole('link').click()
  await expect(manager.getByRole('heading', { level: 1 })).toHaveText('T-104, Post-trip')
  await expect(manager.getByText('this tag was not assigned to this zone of this vehicle')).toBeVisible()
  await expect(manager.getByText('The driver said that the tag could not be read.')).toBeVisible()
  await expect(manager.getByText('Its clock was more than 5 minutes off')).toBeVisible()
  await expect(manager.getByText('It was the right low beam.')).toBeVisible()
  const photo = manager.getByRole('img', { name: 'Photo of Lights, 1 of 1' })
  await photo.scrollIntoViewIfNeeded()
  await expect.poll(() => photo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(320)
  const popup = manager.waitForEvent('popup')
  await photo.click()
  const photoTab = await popup
  await expect.poll(() => photoTab.locator('img').evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(320)
  await photoTab.close()
  await manager.getByText('By the phone’s clock').last().scrollIntoViewIfNeeded()
  await expect(manager.getByText('Photo of the zone Rear and coupling, 1 of 1: not here.')).toBeVisible()
  await checkPage(manager, 'inspection')
  const download = manager.waitForEvent('download')
  await manager.getByRole('link', { name: 'Download PDF' }).click()
  expect((await download).suggestedFilename()).toMatch(/^Post-trip T-104 \d{4}-\d{2}-\d{2}\.pdf$/)
  expect((await readFile(await (await download).path())).subarray(0, 5).toString()).toBe('%PDF-')

  // The same inspection, as if the camera had not worked. Another defect would change what later tests count.
  const withoutPhoto = { photo_ids: [], no_photo_reason: 'camera_broken' }
  const noPhoto = 'There is no photo. The driver said that the camera does not work.'
  await manager.route(`**/api/v1/inspections/${id}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    for (const answer of body.record.answers) if (answer.defect) Object.assign(answer.defect, withoutPhoto)
    await route.fulfill({ response, json: body })
  })
  await manager.reload()
  await expect(manager.getByText(noPhoto)).toBeVisible()
  await checkPage(manager, 'inspection-no-photo')
  await manager.route('**/api/v1/defects/*', async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    for (const report of [body.defect, body.events[0]]) Object.assign(report, withoutPhoto)
    await route.fulfill({ response, json: body })
  })
  const list = manager.url()
  const { items: [defect] } = await get('defects')
  await manager.goto(`/defects/${defect.id}`)
  await expect(manager.getByText(noPhoto)).toHaveCount(2)
  await checkPage(manager, 'defect-no-photo')
  await manager.goBack()
  await expect(manager).toHaveURL(list)
  await manager.getByRole('link', { name: 'All inspections' }).click()
  await expect(manager.getByLabel('Verification')).toHaveValue('rejected')
  await context.close()
})
