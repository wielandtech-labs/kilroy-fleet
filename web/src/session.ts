// SPDX-License-Identifier: AGPL-3.0-or-later
import { MutationCache, QueryCache, QueryClient, queryOptions, useQuery, useQueryClient } from '@tanstack/react-query'
import { getMeta, getSession, type Permission, type Role, type User } from './api/client.gen.ts'
import { ApiError, call, hasCode } from './api/errors.ts'

export const sessionKey = ['session']
const metaKey = ['meta']

/** Makes the store for everything read from the server. */
export function newQueryClient(): QueryClient {
  // Any answer can say that the session is over. The sign-in page then replaces the screen.
  const onError = (error: unknown) => {
    if (hasCode(error, 'unauthenticated')) setUser(client, null)
  }
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
    defaultOptions: { queries: { retry: shouldRetry } },
  })
  return client
}

function shouldRetry(failures: number, error: Error): boolean {
  return failures < 2 && error instanceof ApiError && (error.status === 0 || error.status >= 500)
}

/** Records who is signed in, and forgets what an earlier user was shown. */
export function setUser(client: QueryClient, user: User | null) {
  if (client.getQueryData<User | null>(sessionKey)?.id !== user?.id) forgetData(client)
  void client.cancelQueries({ queryKey: sessionKey }) // an answer on its way is out of date
  client.setQueryData(sessionKey, user)
}

function forgetData(client: QueryClient) {
  client.removeQueries({ predicate: ({ queryKey }) => queryKey[0] !== sessionKey[0] && queryKey[0] !== metaKey[0] })
}

/**
 * The signed-in user, or null. It is read again when the browser tab gets focus,
 * to notice changed roles.
 */
export function useSession() {
  const client = useQueryClient()
  return useQuery({
    queryKey: sessionKey,
    queryFn: async (): Promise<User | null> => {
      let user: User | null = null
      try {
        user = (await call(getSession())).user
      } catch (error) {
        if (!hasCode(error, 'unauthenticated')) throw error
      }
      if (client.getQueryData<User | null>(sessionKey)?.id !== user?.id) forgetData(client)
      return user
    },
    staleTime: 60_000, // or every screen would ask again as it opens
  })
}

export const metaQuery = queryOptions({ queryKey: metaKey, queryFn: () => call(getMeta()), staleTime: Infinity })

/** What the server says about itself. */
export function useMeta() {
  return useQuery(metaQuery)
}

/** The organization's name, or '' until it is known. */
export function useOrgName(): string {
  return useMeta().data?.organization_name ?? ''
}

/** Whether to offer what only admins can do. The server checks again on every request. */
export function useIsAdmin(): boolean {
  const { data: user } = useSession()
  return !!user && hasRole(user, [])
}

export interface Access {
  roles: Role[]
  /** Lets its holders in as well, whatever their role. */
  permission?: Permission
}

/** Whether to offer a screen to the user. The server checks again on every request. */
export function canOpen(user: User, { roles, permission }: Access): boolean {
  return hasRole(user, roles) || (!!permission && user.permissions.includes(permission))
}

/** Whether the user holds one of the roles. Admins can do everything that other roles can. */
export function hasRole(user: User, roles: Role[]): boolean {
  return user.roles.some((role) => role === 'admin' || roles.includes(role))
}
