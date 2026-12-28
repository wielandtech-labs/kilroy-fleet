// SPDX-License-Identifier: Apache-2.0
import type { Meta, SyncReference } from '../../api/client.gen'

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

type Handler = (body: Record<string, string>, token: string | undefined, query: URLSearchParams) => Response | Promise<Response>

export const json = (status: number, body: unknown, headers?: Record<string, string>) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status, headers })

export const refuse = (status: number, code: string, headers?: Record<string, string>) =>
  json(status, { title: code, status, code }, headers)

const id = (kind: string, number: number) => `${kind}-${number}`

export const vehicle = (number: number, more: object = {}) => ({
  id: id('vehicle', number),
  unit_number: `T-${number}`,
  type_id: id('type', 1),
  site_id: id('site', 1),
  vin: null,
  serial_number: `SN-${number}`,
  plate: null,
  meter_unit: 'mi' as const,
  status: 'active' as const,
  vehicle_status: 'ok' as const,
  hold: null,
  warnings: [],
  pending_defects: [],
  ...more,
})

export const defect = (id: string, severity: 'safety' | 'minor' = 'safety') => ({
  id,
  component_id: 'component-1',
  zone_name: 'Front',
  component_name: 'Lights',
  status: 'open' as const,
  severity,
  reported_at: '2026-12-28T06:00:00Z',
  note: `Note of ${id}`,
})

export const hold = {
  id: 'hold-1',
  reason: 'Insurance claim',
  placed_by: 'mia',
  placed_at: '2026-12-28T06:00:00Z',
  released_by: null,
  released_at: null,
  release_reason: null,
}

export const templateVersion = (number: number) => ({
  id: id('version', number),
  vehicle_type_id: id('type', 1),
  inspection_type: 'pre_trip' as const,
  number,
  rule_set: 'none' as const,
  published_at: '2026-12-28T06:00:00Z',
  zones: [],
})

export const tag = (number: number) => ({
  id: id('tag', number),
  public_id_sha256: number.toString(16).padStart(64, '0'),
  vehicle_id: id('vehicle', number),
  zone_id: id('zone', 1),
})

/** One page of changes. Without `more`, it is empty, and the last one. */
export const changes = (cursor: string, more: Partial<SyncReference> = {}): SyncReference => ({
  reset: false,
  cursor,
  more: false,
  sites: [],
  vehicle_types: [],
  vehicles: [],
  template_versions: [],
  tags: [],
  removed_ids: [],
  ...more,
})

/** A fleet with two vehicles, one template and one tag. */
export const wholeFleet = changes('1', {
  reset: true,
  sites: [{ id: id('site', 1), name: 'North', time_zone: 'America/Chicago', status: 'active' }],
  vehicle_types: [{ id: id('type', 1), name: 'Tractor', inspection_types: ['pre_trip'], rule_set: 'none' }],
  vehicles: [vehicle(1), vehicle(2)],
  template_versions: [templateVersion(1)],
  tags: [tag(1)],
})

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
    'GET /api/v1/sync/reference': (_, token, query) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      return json(200, query.has('cursor') ? changes(query.get('cursor')!) : wholeFleet)
    },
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
      const { origin, pathname, searchParams } = new URL(url)
      const route = `${method} ${pathname}`
      this.requests.push(`${method} ${origin === kilroyUrl ? '' : origin}${pathname}`)
      const token = new Headers(init.headers).get('Authorization')?.replace('Bearer ', '')
      const body = typeof init.body === 'string' ? JSON.parse(init.body) : {}
      return this.routes[route](body, token, searchParams)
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
