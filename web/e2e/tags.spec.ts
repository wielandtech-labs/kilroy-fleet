// SPDX-License-Identifier: AGPL-3.0-or-later

// Tags the vehicle that fleet.spec.ts leaves behind.
import { readFile } from 'node:fs/promises'
import { expect } from '@playwright/test'
import { admin, checkPage, signIn, sizes, test } from './helpers.ts'

test('an admin tags a truck, prints its labels and replaces a tag', async ({ page }) => {
  test.setTimeout(120_000) // checkPage looks at each screen twice
  await page.setViewportSize(sizes[1])
  await page.goto('/tags')
  await signIn(page, admin)
  await expect(page.getByText('1 vehicle is not listed, because its type has no published inspection template.')).toBeVisible()

  // templates.spec.ts does this in the editor.
  const types = await (await page.request.get('/api/v1/vehicle-types')).json()
  const tractor = types.items.find((type: { name: string }) => type.name === 'Tractor').id
  const drafts = await (await page.request.get(`/api/v1/template-drafts?vehicle_type_id=${tractor}&inspection_type=post_trip`)).json()
  const draft = drafts.items[0]
  const component = { name: 'Lights', allowed_answers: ['ok', 'defect'], default_severity: 'safety' }
  const zones = ['Front', 'Rear and coupling'].map((name) => ({ name, components: [component] }))
  const saved = await (await page.request.put(`/api/v1/template-drafts/${draft.id}`, { data: { revision: draft.revision, zones } })).json()
  const { uncovered_items } = await (await page.request.get(`/api/v1/template-drafts/${draft.id}/coverage`)).json()
  const published = await page.request.post(`/api/v1/template-drafts/${draft.id}/publish`, {
    data: { revision: saved.revision, confirmed_uncovered_items: uncovered_items },
  })
  expect(published.status()).toBe(201)

  await page.reload()
  await expect(page.getByRole('row', { name: /T-104/ })).toHaveCount(2)
  await checkPage(page, 'tags-missing')

  await page.getByRole('link', { name: 'Spare tags' }).click()
  await expect(page.getByText('No spare tags')).toBeVisible()
  await page.getByRole('button', { name: 'Create tags' }).click()
  await page.getByLabel('How many').fill('2')
  await checkPage(page, 'tags-create-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Create tags' }).click()
  await expect(page.getByRole('rowheader')).toHaveCount(2)
  await checkPage(page, 'tags-spare')
  const code = (await page.getByRole('rowheader').first().textContent())!

  await page.getByRole('link', { name: 'All tags' }).click()
  await page.getByRole('button', { name: 'Assign a tag to T-104, Front' }).click()
  await page.getByLabel('New tag for this zone').selectOption(code)
  await checkPage(page, 'tags-assign-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Assign a tag' }).click()
  await expect(page.getByText('T-104, Front has a tag now.')).toBeVisible()
  await expect(page.getByRole('row', { name: /T-104/ })).toHaveCount(1)
  await page.getByRole('button', { name: 'Assign a tag to T-104, Rear and coupling' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Assign a tag' }).click()
  await expect(page.getByText('No zone that needs a tag is missing one, within these filters.')).toBeVisible()

  await page.getByRole('button', { name: 'Print labels' }).click()
  await expect(page.getByText('This makes a PDF with 2 labels.')).toBeVisible()
  await checkPage(page, 'tags-print-dialog')
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Download PDF' }).click()
  const file = await download
  expect(file.suggestedFilename()).toBe('tag-labels.pdf')
  expect((await readFile(await file.path())).subarray(0, 5).toString()).toBe('%PDF-')
  if (process.env.SCREENSHOTS) await file.saveAs(`${process.env.SCREENSHOTS}/tag-labels.pdf`)

  await page.getByLabel('Show').selectOption('All zones')
  await expect(page.getByRole('row', { name: /T-104 Front/ })).toContainText(code)
  await page.getByRole('button', { name: 'Replace the tag of T-104, Front' }).click()
  await page.getByLabel('Reason').fill('Fell off')
  await checkPage(page, 'tags-replace-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Replace' }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(page.getByRole('row', { name: /T-104 Front/ })).not.toContainText(code)
  await checkPage(page, 'tags-all')

  await page.setViewportSize(sizes[1])
  const retired = (await (await page.request.get('/api/v1/tags?status=retired')).json()).items
  expect(retired).toHaveLength(1)
  await page.goto(`/t/${retired[0].public_id}`)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('This is a vehicle inspection tag')
  for (const secret of ['T-104', 'Front', 'Example Freight', 'Dana']) await expect(page.locator('html')).not.toContainText(secret)
  await checkPage(page, 'tag-help')
})
