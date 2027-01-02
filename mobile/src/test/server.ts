// SPDX-License-Identifier: Apache-2.0
import { createHash } from 'node:crypto'
import type {
  Certification,
  InspectionRecord,
  InspectionSubmission,
  LastReport,
  Meta,
  NewCrashReport,
  PhoneReport,
  ReportReviewRecord,
  ReportReviewSubmission,
  ReviewDefect,
  SyncReference,
} from '../../api/client.gen'

export const kilroyUrl = 'https://kilroy.example.com'

export const meta: Meta = {
  server_version: '1.4.0',
  organization_name: 'Example Freight',
  minimum_app_version: '0.0.0',
  public_url: kilroyUrl,
  work_accounts: false,
}

const user = {
  id: '01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3',
  name: 'Dana Reyes',
  email: 'dana@example.com',
}

type Handler = (body: Record<string, string>, token: string | undefined, query: URLSearchParams, id: string) => Response | Promise<Response>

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
  last_report: null,
  unreviewed_defects: [],
  ...more,
})

export const certification = (more: Partial<Certification> = {}): Certification => ({
  id: 'certification-1',
  kind: 'repaired',
  statement: 'I certify that the defect described in this record has been repaired.',
  statement_version: 1,
  signer_id: 'max',
  signed_at: '2026-12-28T05:30:00Z',
  revision: 2,
  record_sha256: 'ab'.repeat(32),
  ...more,
})

/** A defect of a last report. It is certified, and nobody has reviewed that. */
export const reviewDefect = (id: string, more: Partial<ReviewDefect> = {}): ReviewDefect => ({
  id,
  revision: 3,
  zone_name: 'Front',
  component_name: 'Lights',
  status: 'resolved',
  severity: 'safety',
  reported_at: '2026-12-27T20:00:00Z',
  note: `Note of ${id}`,
  certification: certification(),
  ...more,
})

export const lastReport = (...defects: ReviewDefect[]): LastReport => ({
  inspection_id: 'report-1',
  inspection_type: 'post_trip',
  driver_id: 'dora',
  completed_at: '2026-12-27T20:00:00Z',
  defects,
  amendments: [],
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
  vehicle_types: [{ id: id('type', 1), name: 'Tractor', inspection_types: ['pre_trip'], rule_set: 'none', can_tow: true, can_be_towed: false }],
  vehicles: [vehicle(1), vehicle(2)],
  template_versions: [templateVersion(1)],
  tags: [tag(1)],
})

/** The text of a tag's QR code. The app does not care about the host. */
export const tagText = (letter: string) => `https://any.example.com/t/${letter.repeat(25)}a`

const placed = (letter: string, vehicleNumber: number, zone: string) => ({
  id: id('tag', letter.charCodeAt(0)),
  public_id_sha256: createHash('sha256').update(`${letter.repeat(25)}a`).digest('hex'),
  vehicle_id: id('vehicle', vehicleNumber),
  zone_id: zone,
})

const component = (name: string, more: object = {}) => ({
  id: name.toLowerCase(),
  name,
  instructions: '',
  allowed_answers: ['ok' as const, 'defect' as const],
  default_severity: 'safety' as const,
  defect_needs_photo: false,
  ...more,
})

const zoneOf = (name: string, ...components: ReturnType<typeof component>[]) => ({
  id: name.toLowerCase(),
  name,
  requires_scan: true,
  components,
})

const checklist = (number: number, typeNumber: number, type: 'pre_trip' | 'post_trip', zones: ReturnType<typeof zoneOf>[]) => ({
  ...templateVersion(number),
  vehicle_type_id: id('type', typeNumber),
  inspection_type: type,
  zones,
})

const front = zoneOf('Front', component('Lights', { instructions: 'Switch them on.' }), component('Glass', { defect_needs_photo: true }))
const cab = { ...zoneOf('Cab', component('Papers', { allowed_answers: ['ok', 'defect', 'not_applicable'] })), requires_scan: false }
const nose = zoneOf('Nose', component('Hoses', { default_severity: 'minor' }))

/**
 * T-1 and T-2 are tractors and T-3 to T-7 trailers. Tag b is at the front of T-1, c at its rear,
 * which only the post-trip has, d at the front of T-2, e at the nose of T-3, and f on a retired vehicle.
 */
export const walkaroundFleet = changes('1', {
  reset: true,
  sites: wholeFleet.sites,
  vehicle_types: [
    { id: id('type', 1), name: 'Tractor', inspection_types: ['pre_trip', 'post_trip', 'pre_shift'], rule_set: 'none', can_tow: true, can_be_towed: false },
    { id: id('type', 2), name: 'Trailer', inspection_types: ['pre_trip'], rule_set: 'none', can_tow: false, can_be_towed: true },
  ],
  vehicles: [vehicle(1), vehicle(2), ...[3, 4, 5, 6, 7].map((number) => vehicle(number, { type_id: id('type', 2) }))],
  template_versions: [
    checklist(1, 1, 'pre_trip', [cab, front]),
    checklist(2, 1, 'post_trip', [front, zoneOf('Rear', component('Coupling'))]),
    checklist(3, 2, 'pre_trip', [nose]),
  ],
  tags: [placed('b', 1, 'front'), placed('c', 1, 'rear'), placed('d', 2, 'front'), placed('e', 3, 'nose'), placed('f', 99, 'front')],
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
  roles = ['driver']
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
    'GET /api/v1/session': (_, token) => (this.accepts(token) ? json(200, { user: { ...user, roles: this.roles } }) : refuse(401, 'unauthenticated')),
    'GET /api/v1/sync/reference': (_, token, query) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      return json(200, query.has('cursor') ? changes(query.get('cursor')!) : wholeFleet)
    },
    // The last part of an address is its ID.
    'PUT /api/v1/photos/{id}': (_, token, _query, id) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      this.photos.add(id)
      return json(204, null)
    },
    'PUT /api/v1/inspections/{id}': (body, token, _, id) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      const { record } = body as unknown as InspectionSubmission
      const earlier = this.inspections.get(id)
      if (earlier && JSON.stringify(earlier) !== JSON.stringify(record)) return refuse(409, 'inspection_differs')
      this.inspections.set(id, record)
      return json(200, { record })
    },
    'PUT /api/v1/report-reviews/{id}': (body, token, _, id) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      const { record } = body as unknown as ReportReviewSubmission
      this.reviews.set(id, record)
      return json(200, { record })
    },
    'PUT /api/v1/phones/{id}': (body, token, _, id) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      this.phones.push({ id, ...(body as unknown as PhoneReport) })
      return json(204, null)
    },
    'PUT /api/v1/crash-reports/{id}': (body, token, _, id) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      this.crashes.set(id, body as unknown as NewCrashReport)
      return json(204, null)
    },
    'DELETE /api/v1/session': (_, token) => {
      if (!this.accepts(token)) return refuse(401, 'unauthenticated')
      this.signedOut = true
      return json(204, null)
    },
  }
  /** What the phone sent, by its ID. */
  readonly inspections = new Map<string, InspectionRecord>()
  readonly reviews = new Map<string, ReportReviewRecord>()
  readonly photos = new Set<string>()
  /** What phones said they hold, one after another. */
  readonly phones: (PhoneReport & { id: string })[] = []
  readonly crashes = new Map<string, NewCrashReport>()
  private expired = 0

  constructor() {
    globalThis.fetch = (async (url: string, { method = 'GET', ...init }: RequestInit = {}) => {
      if (!this.online) throw new TypeError('fetch failed')
      const { origin, pathname, searchParams } = new URL(url)
      const route = `${method} ${pathname}`
      this.requests.push(`${method} ${origin === kilroyUrl ? '' : origin}${pathname}`)
      const token = new Headers(init.headers).get('Authorization')?.replace('Bearer ', '')
      const body = typeof init.body === 'string' ? JSON.parse(init.body) : {}
      const [, start, id] = /^(.*\/)([^/]+)$/.exec(route)!
      return (this.routes[route] ?? this.routes[`${start}{id}`])(body, token, searchParams, id)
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
      user: { ...user, roles: this.roles },
      access_token: `access-${this.issued}`,
      access_token_expires_at: '2026-12-28T07:00:00Z',
      refresh_token: `refresh-${this.issued}`,
    })
  }
}
