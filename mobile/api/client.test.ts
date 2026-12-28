// SPDX-License-Identifier: Apache-2.0
import { getMeta } from './client.gen'
import { setServerUrl } from './server'

const realFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = realFetch
})

test('needs a server address', async () => {
  await expect(getMeta()).rejects.toThrow('The server address is not set')
})

test("reads the details of the driver's own server", async () => {
  const meta = { server_version: '1.4.0', organization_name: 'Example Freight', minimum_app_version: '1.2.0', public_url: 'https://kilroy.example.com' }
  const fetch = jest.fn(async () => new Response(JSON.stringify(meta)))
  globalThis.fetch = fetch as typeof globalThis.fetch

  setServerUrl('https://kilroy.example.com/')
  const response = await getMeta()

  expect(fetch).toHaveBeenCalledWith('https://kilroy.example.com/api/v1/meta', { method: 'GET' })
  expect(response).toMatchObject({ status: 200, data: meta })
})
