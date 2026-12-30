// SPDX-License-Identifier: AGPL-3.0-or-later
import { vi, type Mock } from 'vitest'
import type { Role, User } from '../api/client.gen.ts'

type Answer = (url: string, init?: RequestInit) => Response | Promise<Response>

export function problem(status: number, code: string, headers?: HeadersInit): Response {
  return Response.json({ title: code, status, code }, { status, headers })
}

export function userWith(...roles: Role[]): User {
  return { id: `user-${roles.join('-')}`, name: 'Dana Reyes', email: 'dana@example.com', roles, permissions: [], active: true }
}

interface Server {
  user: User | null
  /** Who signs in next. */
  next: User | null
  answers: Record<string, Answer>
  fetch: Mock<(url: string, init?: RequestInit) => Promise<Response>>
}

/**
 * Stands in for the server. Give it the signed-in user, or null, and any answers to change,
 * such as { 'POST /api/v1/session': () => problem(403, 'invalid_credentials') }.
 */
export function fakeServer(user: User | null, answers: Record<string, Answer> = {}): Server {
  const server: Server = {
    user,
    next: null,
    answers: {
      'GET /api/v1/meta': () =>
        Response.json({ server_version: '1.0.0', organization_name: 'Example Freight', minimum_app_version: '0.0.0', public_url: 'https://kilroy.example.com', work_accounts: false }),
      'GET /api/v1/session': () => (server.user ? Response.json({ user: server.user }) : problem(401, 'unauthenticated')),
      'POST /api/v1/session': () => {
        server.user = server.next
        return Response.json({ user: server.user })
      },
      'DELETE /api/v1/session': () => {
        server.user = null
        return new Response(null, { status: 204 })
      },
      ...answers,
    },
    fetch: vi.fn(async (url: string, init?: RequestInit) => {
      const path = url.split('?')[0]
      return server.answers[`${init?.method ?? 'GET'} ${path}`]?.(url, init) ?? problem(404, 'not_found')
    }),
  }
  vi.stubGlobal('fetch', server.fetch)
  return server
}
