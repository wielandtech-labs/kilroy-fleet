// SPDX-License-Identifier: AGPL-3.0-or-later

// Sets up a fleet as an admin would, against the built server and a real database.
import { readFile } from 'node:fs/promises'
import { expect } from '@playwright/test'
import jsqr from 'jsqr'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

const header = 'unit_number,type,site,vin,serial_number,plate,meter_unit'
const csv = (...rows: string[]) => ({ name: 'fleet.csv', mimeType: 'text/csv', buffer: Buffer.from([header, ...rows, ''].join('\r\n')) })

test('an admin adds a site, imports vehicles and creates a driver; a manager only looks', async ({ page, browser }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/vehicles')
  await signIn(page, admin)
  await expect(page.getByText('No vehicles yet')).toBeVisible()
  await checkPage(page, 'vehicles-empty')

  await page.getByRole('link', { name: 'Vehicles need a site. Add one first.' }).click()
  await page.getByRole('button', { name: 'Add a site' }).click()
  await page.getByLabel('Name', { exact: true }).fill('North yard')
  await page.getByLabel('Time zone', { exact: true }).selectOption('America/Chicago')
  await checkPage(page, 'site-dialog')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('rowheader', { name: 'North yard' })).toBeVisible()
  await expect(page.getByRole('dialog')).toBeHidden()
  await checkPage(page, 'sites')

  await page.getByRole('link', { name: 'Vehicle types' }).click()
  // A new organization starts with these.
  await expect(page.getByRole('rowheader')).toHaveText(['Bus', 'Concrete mixer', 'Straight truck', 'Tractor', 'Trailer'])
  await page.getByRole('button', { name: 'Add a vehicle type' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Yard truck')
  await page.getByLabel('Pre-trip').check()
  await page.getByLabel('Post-trip').check()
  await page.getByLabel('Rule set').selectOption('fmcsa_396')
  await page.getByLabel('Can tow trailers').check()
  await checkPage(page, 'vehicle-type-dialog')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('row', { name: /^Yard truck Pre-trip, Post-trip FMCSA.* Can tow / })).toBeVisible()
  await checkPage(page, 'vehicle-types')

  await page.getByRole('link', { name: 'Vehicles', exact: true }).click()
  await page.getByRole('link', { name: 'Import CSV' }).click()
  const file = page.getByLabel('CSV file')
  await file.setInputFiles(csv('T-104,Tractor,North yard,1M8GDM9AXKP042788,,ABC 123,mi', 'T-105,Tractor,Nroth yard,,SN-105,,miles'))
  await expect(page.getByRole('alert')).toContainText('The file has 2 mistakes')
  const bad = page.getByRole('row').filter({ has: page.getByRole('rowheader', { name: '3', exact: true }) })
  await expect(bad).toContainText('site: there is no site named "Nroth yard"')
  await expect(bad).toContainText('T-105')
  await expect(page.getByRole('button', { name: 'Import' })).toHaveCount(0)
  await checkPage(page, 'import-errors')

  await file.setInputFiles(csv('T-104,Tractor,North yard,1M8GDM9AXKP042788,,ABC 123,mi', 'T-105,Tractor,North yard,1M8GDM9A1KP042788,,,mi'))
  await expect(page.getByText('Add 2 vehicles')).toBeVisible()
  await checkPage(page, 'import-preview')
  await page.getByRole('button', { name: 'Import' }).click()
  await expect(page.getByText('The import is saved. Added: 2. Updated: 0.')).toBeVisible()
  await expect(page.getByRole('rowheader')).toHaveText(['T-104', 'T-105'])
  await checkPage(page, 'vehicles')

  const download = page.waitForEvent('download')
  await page.getByRole('link', { name: 'Export CSV' }).click()
  expect(await readFile(await (await download).path(), 'utf8')).toContain('T-104,Tractor,North yard,1M8GDM9AXKP042788,,ABC 123,mi')

  await page.getByRole('button', { name: 'Edit T-105' }).click()
  await page.getByLabel('License plate').fill('XYZ 789')
  await checkPage(page, 'vehicle-dialog')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('row', { name: /T-105/ })).toContainText('XYZ 789')
  await page.getByRole('button', { name: 'Retire T-105' }).click()
  await checkPage(page, 'retire-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Retire' }).click()
  await expect(page.getByRole('rowheader')).toHaveText(['T-104'])

  // A site can be retired once no active vehicle is there, and then no vehicle can go there.
  await page.getByRole('link', { name: 'Sites' }).click()
  await page.getByRole('button', { name: 'Retire North yard' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Retire' }).click()
  await expect(page.getByRole('alert')).toHaveText('1 active vehicle is at this site. Move it to another site or retire it first.')
  await checkPage(page, 'site-in-use')
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('button', { name: 'Add a site' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Old yard')
  await page.getByLabel('Time zone', { exact: true }).selectOption('America/Chicago')
  await page.getByRole('button', { name: 'Save' }).click()
  await page.getByRole('button', { name: 'Retire Old yard' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Retire' }).click()
  await expect(page.getByText('Old yard is retired.')).toBeVisible()
  await expect(page.getByRole('rowheader')).toHaveText(['North yard'])
  await page.getByLabel('Fleet status').selectOption('Active and retired')
  await expect(page.getByRole('row', { name: /^Old yard/ })).toContainText('Retired')
  await checkPage(page, 'sites-retired')
  await page.getByRole('link', { name: 'Vehicles', exact: true }).click()
  await page.getByRole('button', { name: 'Edit T-104' }).click()
  await expect(page.getByRole('dialog').getByLabel('Site').getByRole('option')).toHaveText(['Choose one', 'North yard'])
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('link', { name: 'Import CSV' }).click()
  await file.setInputFiles(csv('T-106,Tractor,Old yard,,SN-106,,mi'))
  await expect(page.getByText('site: the site "Old yard" is retired; reactivate it first, or choose another one')).toBeVisible()

  await page.getByRole('link', { name: 'Users' }).click()
  await page.getByRole('button', { name: 'Add a user' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Robin Diaz')
  await page.getByLabel('Email address', { exact: true }).fill('robin@example.com')
  await page.getByLabel('Driver').check()
  await checkPage(page, 'user-dialog')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Robin Diaz')
  await expect(page.getByText('Robin Diaz is not signed in on any device.')).toBeVisible()
  await page.getByRole('button', { name: 'Make a password link' }).click()
  await expect(page.getByLabel('Link', { exact: true })).toHaveValue(/\/reset-password#token=/)
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
  await page.getByRole('link', { name: 'Users' }).click()
  await expect(page.getByRole('row', { name: /Robin Diaz/ })).toContainText('Driver')
  await checkPage(page, 'users')
  await page.getByRole('link', { name: 'Dana Reyes' }).click()
  await expect(page.getByText('This device').first()).toBeVisible()
  await checkPage(page, 'user')

  const context = await browser.newContext({ baseURL: process.env.KILROY_PUBLIC_URL, viewport: sizes[1] })
  const manager = await context.newPage()
  await manager.goto('/vehicles')
  await signIn(manager, 'manager@example.com')
  await expect(manager.getByRole('rowheader')).toHaveText(['T-104'])
  await expect(manager.getByRole('main').getByRole('button')).toHaveText(['Clear filters'])
  await checkPage(manager, 'vehicles-manager')
  await manager.goto('/users')
  await expect(manager.getByRole('heading', { level: 1 })).toHaveText('You cannot open this page')
  const refused = await manager.request.post('/api/v1/users', { data: { name: 'X', email: 'x@example.com', roles: ['driver'] } })
  expect(refused.status()).toBe(403)
  await context.close()
})

test('the enrollment code holds the address of the server', async ({ page }) => {
  await page.goto('/enroll')
  await signIn(page, 'manager@example.com')
  await expect(page.getByText(process.env.KILROY_PUBLIC_URL!, { exact: true })).toBeVisible()
  await checkPage(page, 'enroll')
  const svg = await page.getByRole('img', { name: 'QR code with the address of this server' })
    .evaluate((element) => new XMLSerializer().serializeToString(element))
  const blank = await page.context().newPage() // the dashboard's policy allows no data: images
  const code = await blank.evaluate(async (source) => {
    const image = new Image()
    image.src = `data:image/svg+xml,${encodeURIComponent(source)}`
    await image.decode()
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 512
    const context = canvas.getContext('2d')!
    context.drawImage(image, 0, 0, 512, 512)
    return [...context.getImageData(0, 0, 512, 512).data]
  }, svg)
  expect(jsqr.default(new Uint8ClampedArray(code), 512, 512)?.data).toBe(process.env.KILROY_PUBLIC_URL)
})
