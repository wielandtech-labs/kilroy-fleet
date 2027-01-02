// SPDX-License-Identifier: Apache-2.0
import { FakeServer, json, refuse } from './server'

interface Driver {
  id: string
  pin: string
  /** The driver has to choose their own PIN first. */
  temporary?: boolean
}

/** A server whose drivers can sign in with a PIN on a phone that an admin set up. Each session has its own tokens. */
export class PinServer extends FakeServer {
  readonly drivers: Record<string, Driver> = {
    A1: { id: 'ana', pin: '493817' },
    B2: { id: 'ben', pin: '205964' },
  }
  offlineDays = 7
  phoneSecret: string | null = null
  /** Who sent each inspection, by its ID. */
  readonly sentBy = new Map<string, string>()
  readonly bodies: Record<string, string>[] = []
  private readonly sessions: { user: string; access: string; refresh: string }[] = []
  private pinTokens = 0

  constructor() {
    super()
    this.roles = ['admin']
    const refresh = this.routes['POST /api/v1/app-session/refresh']
    Object.assign(this.routes, {
      'POST /api/v1/enrolled-phones': ({ name }: Record<string, string>) => {
        this.phoneSecret = 'phone-secret'
        return json(201, { phone: { id: 'phone', name, enrolled_by: 'dana', enrolled_at: '2026-12-28T06:00:00Z' }, phone_secret: this.phoneSecret })
      },
      'POST /api/v1/app-session/pin': (body: Record<string, string>) => {
        this.bodies.push(body)
        const driver = this.drivers[body.driver_code]
        if (this.phoneSecret === null || body.phone_secret !== this.phoneSecret) return refuse(403, 'phone_not_enrolled')
        if (driver?.pin !== body.pin) return refuse(403, 'invalid_credentials')
        if (driver.temporary && body.new_pin === undefined) return refuse(403, 'pin_change_needed')
        if (body.new_pin !== undefined) Object.assign(driver, { pin: body.new_pin, temporary: false })
        return this.begin(driver.id)
      },
      'POST /api/v1/app-session/refresh': (...request: Parameters<typeof refresh>) => {
        const [{ refresh_token }] = request
        if (!refresh_token.startsWith('pin-')) return refresh(...request)
        const session = this.sessions.find((one) => one.refresh === refresh_token)
        return session ? this.begin(session.user) : refuse(401, 'unauthenticated')
      },
    })
    for (const route of ['GET /api/v1/session', 'GET /api/v1/sync/reference', 'PUT /api/v1/photos/{id}', 'PUT /api/v1/inspections/{id}', 'PUT /api/v1/phones/{id}', 'PUT /api/v1/crash-reports/{id}']) {
      const answer = this.routes[route]
      this.routes[route] = (body, token, query, id) => {
        if (!token?.startsWith('pin-')) return answer(body, token, query, id)
        const user = this.sessions.find((one) => one.access === token)?.user
        if (user === undefined) return refuse(401, 'unauthenticated')
        if (route.endsWith('/session')) return json(200, { user: this.userOf(user) })
        if (route.includes('inspections')) this.sentBy.set(id, user)
        return this.asSignedIn(() => answer(body, `access-${this.issued}`, query, id))
      }
    }
  }

  /** Ends the sessions of a driver, as a new PIN from an admin does. */
  endSessions(user: string) {
    for (const session of this.sessions.filter((one) => one.user === user)) this.sessions.splice(this.sessions.indexOf(session), 1)
  }

  /** Makes every access token of a driver end, but not the refresh token. */
  expire(user: string) {
    for (const session of this.sessions) if (session.user === user) session.access = 'expired'
  }

  private asSignedIn(answer: () => Response | Promise<Response>) {
    const before = this.signedOut
    this.signedOut = false
    const result = answer()
    this.signedOut = before
    return result
  }

  private userOf = (id: string) => ({ id, name: `Driver ${id}`, email: `${id}@example.com`, roles: ['driver'] })

  private begin(user: string) {
    this.endSessions(user)
    const number = ++this.pinTokens
    this.sessions.push({ user, access: `pin-access-${number}`, refresh: `pin-refresh-${number}` })
    return json(200, {
      user: this.userOf(user),
      access_token: `pin-access-${number}`,
      access_token_expires_at: '2026-12-28T07:00:00Z',
      refresh_token: `pin-refresh-${number}`,
      pin_offline_days: this.offlineDays,
    })
  }
}
