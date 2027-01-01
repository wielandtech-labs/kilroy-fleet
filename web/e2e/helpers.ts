// SPDX-License-Identifier: AGPL-3.0-or-later
import { test as base, type BrowserContext, type Page, expect } from '@playwright/test'
import axe from 'axe-core'

/**
 * Fails a test when any page in it breaks the content security policy. A test that breaks it
 * on purpose takes the messages out of `policyProblems`.
 */
export const test = base.extend<{ policyProblems: string[] }>({
  policyProblems: [async ({ browser }, use) => {
    const problems: string[] = []
    const watch = (context: BrowserContext) => {
      context.on('console', (message) => {
        if (message.text().includes('Content Security Policy')) problems.push(message.text())
      })
    }
    browser.on('context', watch) // also those that a test opens itself
    await use(problems)
    browser.off('context', watch)
    expect(problems, 'what the content security policy blocked').toEqual([])
  }, { auto: true }],
})

export const password = 'correct horse battery'
export const admin = 'dana@example.com'

export const sizes = [
  { width: 360, height: 740 },
  { width: 1440, height: 900 },
]

export async function signIn(page: Page, email: string) {
  await page.getByLabel('Email address').fill(email)
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
}

/** Checks accessibility, and that nothing sticks out sideways, at both widths. */
export async function checkPage(page: Page, name: string) {
  for (const size of sizes) {
    await page.setViewportSize(size)
    await page.evaluate(axe.source)
    const problems = await page.evaluate(async () => {
      const { violations } = await (globalThis as unknown as { axe: typeof axe }).axe.run()
      return violations.map((v) => `${v.id}: ${v.nodes.map((node) => node.html).join(' ')}`)
    })
    expect(problems, `${name} at ${size.width} px`).toEqual([])
    const width = await page.evaluate(() => document.documentElement.scrollWidth)
    expect(width, `width of ${name}`).toBeLessThanOrEqual(size.width)
    if (process.env.SCREENSHOTS) { // a folder to put them in
      await page.screenshot({ path: `${process.env.SCREENSHOTS}/${name}-${size.width}.png`, fullPage: true })
    }
  }
}
