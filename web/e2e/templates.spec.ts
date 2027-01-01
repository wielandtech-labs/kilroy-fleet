// SPDX-License-Identifier: AGPL-3.0-or-later

// Builds templates in the editor, against the built server and a real database.
import { expect, type Page } from '@playwright/test'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

async function addZone(page: Page, name: string) {
  await page.getByRole('button', { name: 'Add a zone' }).click()
  await page.getByLabel('Name', { exact: true }).fill(name)
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
}

async function addComponent(page: Page, zone: string, name: string, items: string[]) {
  await page.getByRole('button', { name: `Add a component to ${zone}` }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Severity of a defect').selectOption('Safety-critical')
  for (const item of items) await dialog.getByLabel(item, { exact: true }).check()
  await dialog.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(dialog).toBeHidden()
}

/** The names of the components in the editor, in order, by zone. */
const outline = (page: Page) => page.locator('.zone').evaluateAll((zones) =>
  zones.map((zone) => [zone.querySelector('h3')!.textContent, ...[...zone.querySelectorAll('.component-name')].map((name) => name.textContent)]))

test('an admin builds a template from nothing, publishes it, and then a second version', async ({ page }) => {
  test.setTimeout(180_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/templates')
  await signIn(page, admin)
  const post = async (path: string, data: object) => (await page.request.post(`/api/v1/${path}`, { data })).json()
  const type = await post('vehicle-types', { name: 'Box van', inspection_types: ['pre_trip', 'post_trip'], rule_set: 'fmcsa_396' })
  const { items: [site] } = await (await page.request.get('/api/v1/sites')).json()
  for (const unit of ['B-1', 'B-2', 'B-3']) {
    const { id } = await post('vehicles', { unit_number: unit, type_id: type.id, site_id: site.id, serial_number: unit, meter_unit: 'mi' })
    if (unit === 'B-3') await page.request.patch(`/api/v1/vehicles/${id}`, { data: { status: 'retired' } })
  }
  await page.reload()
  await expect(page.getByRole('rowheader', { name: 'Box van, Pre-trip' })).toBeVisible()
  await checkPage(page, 'templates')
  await page.setViewportSize(sizes[1])

  await page.getByRole('link', { name: 'Box van, Pre-trip' }).click()
  await expect(page.getByText('Nothing is published yet.')).toBeVisible()
  await checkPage(page, 'template-new')
  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Start with an empty draft' }).click()
  await expect(page.getByText('11 of 11 items are not covered.')).toBeVisible()
  await page.getByRole('button', { name: 'Publish' }).click()
  await expect(page.getByText('Add at least one zone with a component first.')).toBeVisible()
  await page.getByRole('button', { name: 'Close' }).click()

  await addZone(page, 'Cab')
  await addZone(page, 'Front')
  await addComponent(page, 'Cab', 'Brakes', ['Service brakes', 'Parking brake'])
  await addComponent(page, 'Cab', 'Steering wheel', ['Steering'])
  await addComponent(page, 'Cab', 'Horn', ['Horn'])
  await addComponent(page, 'Front', 'Headlights', ['Lights and reflectors'])
  await expect(page.getByText('6 of 11 items are not covered.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Mark as not applicable: Horn' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Mark as not applicable: Coupling devices' }).click()
  await page.getByLabel('Reason').fill('A box van tows nothing')
  await checkPage(page, 'template-not-applicable-dialog')
  await page.setViewportSize(sizes[1])
  await page.getByRole('dialog').getByRole('button', { name: 'Not applicable' }).click()
  await expect(page.getByText('5 of 11 items are not covered.')).toBeVisible()

  await test.step('leaving with unsaved changes asks first', async () => {
    const address = page.url()
    const question = page.getByRole('dialog', { name: 'Leave without saving?' })
    const leave = {
      link: () => page.getByRole('link', { name: 'Vehicles', exact: true }).click(),
      back: () => page.evaluate(() => window.history.back()),
      'sign out': () => page.getByRole('button', { name: 'Sign out' }).click(),
    }
    for (const [way, go] of Object.entries(leave)) {
      await go()
      await expect(question, way).toBeVisible()
      if (way === 'link') await checkPage(page, 'template-leave-dialog')
      await page.setViewportSize(sizes[1])
      await question.getByRole('button', { name: 'Stay here' }).click()
      await expect(question).toBeHidden()
      expect(page.url()).toBe(address)
    }
    expect((await page.request.get('/api/v1/session')).status()).toBe(200)
    const asked = page.waitForEvent('dialog')
    const closing = page.close({ runBeforeUnload: true })
    const dialog = await asked
    expect(dialog.type()).toBe('beforeunload')
    await dialog.dismiss()
    await closing
    expect(await outline(page)).toEqual([['Cab', 'Brakes', 'Steering wheel', 'Horn'], ['Front', 'Headlights']])
  })

  await test.step('reordering works with only a keyboard', async () => {
    const down = page.getByRole('button', { name: 'Move down: Brakes' })
    await page.getByRole('button', { name: 'Move up: Brakes' }).focus()
    await page.keyboard.press('Tab')
    await expect(down).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.getByText('Brakes is now 2 of 3 in Cab.')).toBeAttached()
    await expect(down).toBeFocused()
    await page.keyboard.press('Enter')
    expect(await outline(page)).toEqual([['Cab', 'Steering wheel', 'Horn', 'Brakes'], ['Front', 'Headlights']])
    await page.keyboard.press('Enter') // already last
    await expect(down).toBeFocused()

    await page.getByRole('button', { name: 'Move up: Front' }).focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('button', { name: 'Move up: Front' })).toBeFocused()
    expect(await outline(page)).toEqual([['Front', 'Headlights'], ['Cab', 'Steering wheel', 'Horn', 'Brakes']])

    // To another zone, through the form.
    await page.getByRole('button', { name: 'Edit: Horn' }).focus()
    await page.keyboard.press('Enter')
    await page.getByRole('dialog').getByLabel('Zone', { exact: true }).focus()
    await page.keyboard.type('Front')
    await page.getByRole('dialog').getByLabel('Name', { exact: true }).focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('button', { name: 'Edit: Horn' })).toBeFocused()
    expect(await outline(page)).toEqual([['Front', 'Headlights', 'Horn'], ['Cab', 'Steering wheel', 'Brakes']])
  })

  await test.step('dragging moves components and zones', async () => {
    const grip = (text: string, row: string) => page.locator(row).filter({ hasText: text }).locator('.grip').first()
    const above = { targetPosition: { x: 40, y: 4 } }
    await grip('Horn', '.components > li').dragTo(page.locator('.components > li', { hasText: 'Brakes' }), above)
    expect(await outline(page)).toEqual([['Front', 'Headlights'], ['Cab', 'Steering wheel', 'Horn', 'Brakes']])
    await grip('Steering wheel', '.zone').dragTo(page.locator('.zone').first(), above)
    expect(await outline(page)).toEqual([['Cab', 'Steering wheel', 'Horn', 'Brakes'], ['Front', 'Headlights']])
    await grip('Brakes', '.components > li').dragTo(page.locator('.zone').nth(1).locator('.zone-head'))
    expect(await outline(page)).toEqual([['Cab', 'Steering wheel', 'Horn'], ['Front', 'Headlights', 'Brakes']])
  })

  await page.getByRole('button', { name: 'Duplicate: Headlights' }).click()
  expect(await outline(page)).toEqual([['Cab', 'Steering wheel', 'Horn'], ['Front', 'Headlights', 'Headlights (copy)', 'Brakes']])
  await page.getByRole('button', { name: 'Edit: Headlights (copy)' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Mirrors and wipers')
  await page.getByLabel('Instructions').fill('Look for cracks.\nRun the wipers.')
  await page.getByLabel('A defect needs a photo').check()
  await page.getByLabel('Lights and reflectors').uncheck()
  await page.getByLabel('Mirrors', { exact: true }).check()
  await page.getByLabel('Wipers', { exact: true }).check()
  await checkPage(page, 'template-component-dialog')
  await page.setViewportSize(sizes[1])
  await page.getByRole('button', { name: 'Apply' }).click()
  await expect(page.getByText('3 of 11 items are not covered.')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Preview at phone width' })).toContainText('Run the wipers.')
  await page.getByRole('button', { name: 'Save draft' }).click()
  await expect(page.getByText('All changes are saved.')).toBeVisible()
  await checkPage(page, 'template-editor')
  await page.setViewportSize(sizes[1])
  await page.reload()
  await expect.poll(() => outline(page)).toEqual([['Cab', 'Steering wheel', 'Horn'], ['Front', 'Headlights', 'Mirrors and wipers', 'Brakes']])

  await page.getByRole('button', { name: 'Publish' }).click()
  const dialog = page.getByRole('dialog', { name: 'Publish version 1' })
  await expect(dialog).toContainText('This affects 2 active vehicles of the type “Box van”.')
  await expect(dialog).toContainText('No component covers these FMCSA items: Tires, Wheels and rims, Emergency equipment.')
  await dialog.getByRole('button', { name: 'Publish' }).click()
  await expect(dialog).toContainText('Confirm this, or go back and cover the items.')
  await checkPage(page, 'template-publish-dialog')
  await page.setViewportSize(sizes[1])
  await dialog.getByLabel('Publish without covering these items').check()
  await dialog.getByRole('button', { name: 'Publish' }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Box van, Pre-trip, version 1')

  await test.step('the next version shows what changed', async () => {
    await page.getByRole('link', { name: 'Back to Box van, Pre-trip' }).click()
    await page.getByRole('button', { name: 'Edit a copy of version 1' }).click()
    await expect(page.getByText('Nothing is different.')).toBeVisible()
    await addComponent(page, 'Front', 'Tires', ['Tires', 'Wheels and rims'])
    await page.getByRole('button', { name: 'Remove: Horn' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
    await expect(page.getByRole('heading', { name: 'Zones', exact: true })).toBeFocused()
    await expect(page.getByText('Front: Tires added')).toBeVisible()
    await page.getByRole('button', { name: 'Publish' }).click() // which saves first
    await page.getByLabel('Publish without covering these items').check()
    await page.getByRole('dialog').getByRole('button', { name: 'Publish' }).click()
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Box van, Pre-trip, version 2')
    await expect(page.getByText('Front: Tires added')).toBeVisible()
    await expect(page.getByText('Cab: Horn removed')).toBeVisible()
    await checkPage(page, 'template-version')
    await page.setViewportSize(sizes[1])
    await page.getByRole('link', { name: 'Back to Box van, Pre-trip' }).click()
    await expect(page.getByRole('rowheader')).toHaveText(['Version 2', 'Version 1'])
    await checkPage(page, 'template-versions')
  })

  await test.step('a zone with the same name in the other inspection is the same zone', async () => {
    await page.setViewportSize(sizes[1])
    await page.goto(`/templates/${type.id}/post_trip`)
    await page.getByRole('button', { name: 'Start with an empty draft' }).click()
    await addZone(page, 'front')
    await addComponent(page, 'front', 'Tires', ['Tires'])
    await page.getByRole('button', { name: 'Save draft' }).click()
    await expect(page.getByText('All changes are saved.')).toBeVisible()
    const read = async (path: string) => (await page.request.get(`/api/v1/${path}`)).json()
    const { items } = await read(`template-versions?vehicle_type_id=${type.id}`)
    const version = await read(`template-versions/${items.at(-1).id}`)
    const draft = await read(`template-drafts/${page.url().split('/').at(-1)}`)
    const ids = ({ zones }: typeof draft) => {
      const zone = zones.find(({ name }: { name: string }) => name.toLowerCase() === 'front')
      return [zone.id, zone.components.find(({ name }: { name: string }) => name === 'Tires').id]
    }
    expect(ids(draft)).toEqual(ids(version))
  })
})

test('a manager reads versions but no drafts', async ({ page }) => {
  await page.setViewportSize(sizes[1])
  await page.goto('/templates')
  await signIn(page, 'manager@example.com')
  await expect(page.getByRole('columnheader')).toHaveText(['Template', 'Current version'])
  await page.getByRole('link', { name: 'Box van, Pre-trip' }).click()
  await expect(page.getByRole('heading', { level: 2 })).toHaveText(['Versions'])
  await page.getByRole('link', { name: 'Version 1' }).click()
  await expect(page.getByText('It cannot be changed.')).toBeVisible()
  await page.goto('/templates/drafts/01234567-89ab-7def-8123-456789abcdef')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('You cannot open this page')
})
