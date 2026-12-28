// SPDX-License-Identifier: AGPL-3.0-or-later
import { afterEach, expect, test, vi } from 'vitest'
import { getMeta } from './client.gen.ts'

afterEach(() => vi.unstubAllGlobals())

test('reads the server details from the same origin', async () => {
  const meta = { server_version: '1.4.0', organization_name: 'Example Freight', minimum_app_version: '1.2.0', public_url: 'https://kilroy.example.com' }
  const fetch = vi.fn(async () => Response.json(meta))
  vi.stubGlobal('fetch', fetch)

  const response = await getMeta()

  expect(fetch).toHaveBeenCalledWith('/api/v1/meta', { method: 'GET' })
  expect(response).toMatchObject({ status: 200, data: meta })
})

test('returns a problem when the request fails', async () => {
  const problem = { title: 'Not ready', status: 503, code: 'not_ready' }
  vi.stubGlobal('fetch', async () => Response.json(problem, { status: 503 }))

  const response = await getMeta()

  if (response.status === 200) throw new Error('expected a failure')
  expect(response.data.code).toBe('not_ready')
})
