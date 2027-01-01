// SPDX-License-Identifier: AGPL-3.0-or-later

// The content security policy in a browser. helpers.ts checks in every other test that no page breaks it.
import { expect } from '@playwright/test'
import { test } from './helpers.ts'

const server = process.env.KILROY_PUBLIC_URL!
const otherSite = 'http://other-site.example'

test('the browser runs no inline script and no script from another host', async ({ page, policyProblems }) => {
  await page.route(`${otherSite}/**`, (route) => route.fulfill({ contentType: 'text/javascript', body: 'window.attacked = "other host"' }))
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Sign in')
  expect(policyProblems).toEqual([])

  await page.evaluate((other) => {
    const inline = document.createElement('script')
    inline.textContent = 'window.attacked = "inline"'
    const handler = document.createElement('div')
    handler.innerHTML = '<button onclick="window.attacked = \'handler\'">Attack</button>'
    const remote = document.createElement('script')
    remote.src = `${other}/attack.js`
    const done = new Promise((resolve) => { remote.onload = remote.onerror = resolve })
    document.body.append(inline, handler, remote)
    handler.querySelector('button')!.click()
    return done
  }, otherSite)

  expect(await page.evaluate(() => 'attacked' in window)).toBe(false)
  await expect.poll(() => policyProblems.length).toBe(3)
  policyProblems.length = 0
})

// The gallery's server is another site to the browser. One that the test makes up is no use here,
// because Chromium keeps such a site away from localhost whatever the policy says.
test('no other site can show a page in a frame', async ({ page, policyProblems }) => {
  for (const path of ['/', '/t/aebagbafaydqqcikbmga2dqpca', '/api/v1/meta']) {
    await page.goto('http://localhost:5174/gallery.html')
    await page.evaluate((src) => {
      const frame = document.createElement('iframe')
      frame.src = src
      document.body.append(frame)
    }, server + path)
    await expect.poll(() => policyProblems.join()).toContain('frame-ancestors')
    expect(policyProblems).toHaveLength(1)
    policyProblems.length = 0
  }
})
