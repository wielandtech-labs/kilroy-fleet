// SPDX-License-Identifier: Apache-2.0
import type { Meta } from '../../api/client.gen'

export const kilroyUrl = 'https://kilroy.example.com'

export const meta: Meta = {
  server_version: '1.4.0',
  organization_name: 'Example Freight',
  minimum_app_version: '0.0.0',
  public_url: kilroyUrl,
}

const user = {
  id: '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3',
  name: 'Dana Reyes',
  email: 'dana@example.com',
  roles: ['driver'],
}

type Handler = (body: Record<string, string>, token: string | undefined) => Response | Promise<Response>

export const json = (status: number, body: unknown, headers?: Record<string, string>) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status, headers })

export const refuse = (status: number, code: string, headers?: Record<string, string>) =>
  json(status, { title: code, status, code }, headers)

/**
 * A Kilroy server that hands out numbered tokens, and like the real one signs the device out
 * when a refresh token is used twice. Replace a route's handler to make it answer differently.
 */
export class FakeServer {
  requests: string[] = []
  issued = 0
  signedOut = true
  online = true
  routes: Record<string, Handler> = {
    'GET /api/v1/meta': () => json(200, meta),
    'POST /api/v1/app-session': ({ password }) =>
      password === 'correct horse' ? this.issue() : refuse(403, 'invalid_credentials'),
    'POST /api/v1/app-session/refresh': ({ refresh_token }) => {
      if (this.signedOut || refresh_token !== `refresh-${this.issued}`) {
        this.signedOut = true
        return refuse(401, 'unauthenticated')
      }
      return this.issue()
    },
    'GET /api/v1/session': (_, token) => (this.accepts(token) ? json(200, { user }) : refuse(401, 'unauthenticated')),
    'DELETE /api/v1/session': (_, token) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      this.signedOut = true
      return json(204, null)
    },
  }
  private expired = 0

  constructor() {
    globalThis.fetch = (async (url: string, { method = 'GET', ...init }: RequestInit = {}) => {
      if (!this.online) throw new TypeError('fetch failed')
      const { origin, pathname } = new URL(url)
      const route = `${method} ${pathname}`
      this.requests.push(`${method} ${origin === kilroyUrl ? '' : origin}${pathname}`)
      const token = new Headers(init.headers).get('Authorization')?.replace('Bearer ', '')
      const body = typeof init.body === 'string' ? JSON.parse(init.body) : {}
      return this.routes[route](body, token)
    }) as typeof fetch
  }

  expireAccessToken() {
    this.expired = this.issued
  }

  count(route: string): number {
    return this.requests.filter((request) => request === route).length
  }

  private accepts(token: string | undefined) {
    return !this.signedOut && token === `access-${this.issued}` && this.issued > this.expired
  }

  private issue() {
    this.issued++
    this.signedOut = false
    return json(200, {
      user,
      access_token: `access-${this.issued}`,
      access_token_expires_at: '2026-12-28T07:00:00Z',
      refresh_token: `refresh-${this.issued}`,
    })
  }
}
