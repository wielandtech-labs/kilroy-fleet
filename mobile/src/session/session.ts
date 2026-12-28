// SPDX-License-Identifier: Apache-2.0
import Constants from 'expo-constants'
import { getSession, refreshAppSession, signInApp, signOut, type AppSession, type Role, type User } from '../../api/client.gen'
import { getServerUrl, setServerUrl } from '../../api/server'
import { readMeta, type ServerProblem } from '../server/meta'
import { ApiError, NoAnswerError, send, type Reply, type SendOptions, type Success } from '../server/send'
import { isOlder } from '../server/version'
import { forgetEarlierInstallation, load, store } from './storage'
import { unsentWork } from './unsent'

export const appVersion = Constants.expoConfig?.version ?? '0.0.0'

export interface Server {
  url: string
  organizationName: string
}

interface Tokens {
  access: string
  refresh: string
}

interface Account {
  /** An earlier version of the app did not keep the roles. They come with the next answer. */
  user: { id: string; name: string; email: string; roles?: Role[] }
  /** Null after the server ended the session. The user stays known, because unsent work is theirs. */
  tokens: Tokens | null
}

export interface State {
  loaded: boolean
  server: Server | null
  /** A server that answered, but that the driver has not confirmed yet. */
  proposed: Server | null
  account: Account | null
  updateRequired: boolean
  connection: 'unknown' | 'connected' | 'offline'
  unsent: number
}

/** A refresh token works once, so a lost answer signs the phone out. Wait longer for it. */
const refreshTimeoutMs = 60_000

/** The connection to one fleet's server, and who is signed in there. */
export class Session {
  private state: State = {
    loaded: false,
    server: null,
    proposed: null,
    account: null,
    updateRequired: false,
    connection: 'unknown',
    unsent: 0,
  }
  private listeners = new Set<() => void>()
  /** Changes with every sign-in and sign-out, so that an old request cannot touch a new session. */
  private generation = 0
  private refreshing: Promise<Tokens> | null = null
  /** The latest search and check. An older one that answers late is ignored. */
  private search = 0
  private checking = 0
  private latestCheck: Promise<void> = Promise.resolve()

  getState = (): State => this.state

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private set(change: Partial<State>) {
    this.state = { ...this.state, ...change }
    for (const listener of this.listeners) listener()
  }

  async load(): Promise<void> {
    const safe = await forgetEarlierInstallation()
    const [server, account] = safe
      ? await Promise.all([load<Server>('server'), load<Account>('account')])
      : [null, null]
    if (server !== null) setServerUrl(server.url)
    this.set({ loaded: true, server, account: server === null ? null : account })
  }

  /**
   * Looks for a server. A server that is `found` waits in `proposed` for the driver to confirm it.
   * The search is `stopped` if there is nothing to confirm, and nothing to say about it.
   */
  async find(url: string): Promise<ServerProblem | 'found' | 'stopped'> {
    const search = ++this.search
    const result = await readMeta(url, { diagnose: true })
    if (this.search !== search) return 'stopped'
    if ('problem' in result) return result.problem
    const { organization_name: organizationName, minimum_app_version: minimum } = result.meta
    if (isOlder(appVersion, minimum)) {
      this.set({ updateRequired: true })
      return 'stopped'
    }
    if (organizationName === '') return 'not_set_up'
    this.set({ proposed: { url, organizationName } })
    return 'found'
  }

  stopFinding(): void {
    this.search++
  }

  async confirmServer(): Promise<void> {
    const server = this.state.proposed
    if (server === null) return
    await store('server', server)
    setServerUrl(server.url)
    this.set({ server, proposed: null, connection: 'connected' })
  }

  async forgetServer(): Promise<void> {
    this.generation++
    this.refreshing = null
    await store('account', null)
    await store('server', null)
    this.set({ server: null, proposed: null, account: null, updateRequired: false, connection: 'unknown' })
  }

  async signIn(email: string, password: string): Promise<void> {
    const deviceName = (Constants.deviceName ?? '').trim().slice(0, 200) || 'Phone'
    const reply = await this.request((options) => signInApp({ email, password, device_name: deviceName }, options))
    const account = accountOf(reply)
    this.generation++
    this.refreshing = null
    await store('account', account)
    this.set({ account, connection: 'connected' })
  }

  /** Signs out on this phone at once, and tells the server if it can be reached. */
  async signOut(): Promise<void> {
    const { account } = this.state
    const refreshing = this.refreshing
    this.generation++
    this.refreshing = null
    await store('account', null)
    this.set({ account: null })
    if (account?.tokens) void this.endSession(account.tokens, refreshing).catch(() => {})
  }

  private async endSession(tokens: Tokens, refreshing: Promise<Tokens> | null): Promise<void> {
    const latest = refreshing === null ? tokens : await refreshing
    try {
      await this.request(signOut, { token: latest.access })
    } catch (error) {
      if (!isSignedOut(error)) throw error
      const renewed = await this.request((options) => refreshAppSession({ refresh_token: latest.refresh }, options))
      await this.request(signOut, { token: renewed.access_token })
    }
  }

  /** Sends a request as the signed-in user. Gets new tokens first if the old ones have expired. */
  async authorized<R extends Reply>(
    request: (options: RequestInit) => Promise<R>,
    { timeout }: Pick<SendOptions, 'timeout'> = {},
  ): Promise<Success<R>> {
    const generation = this.generation
    const used = this.state.account?.tokens
    if (!used) throw new ApiError(401, 'unauthenticated', undefined)
    try {
      return await this.request(request, { token: used.access, timeout })
    } catch (error) {
      if (!isSignedOut(error) || this.generation !== generation) throw error
    }
    const current = this.state.account?.tokens
    // Another request may have fetched new tokens in the meantime.
    const tokens = current && current !== used ? current : await this.refresh()
    if (this.generation !== generation) throw new ApiError(401, 'unauthenticated', undefined)
    return this.request(request, { token: tokens.access, timeout })
  }

  /** Gets new tokens, one request at a time: using a refresh token twice signs the phone out. */
  private refresh(): Promise<Tokens> {
    if (this.refreshing !== null) return this.refreshing
    const refreshing = this.renewTokens().finally(() => {
      if (this.refreshing === refreshing) this.refreshing = null
    })
    this.refreshing = refreshing
    return refreshing
  }

  private async renewTokens(): Promise<Tokens> {
    const generation = this.generation
    const old = this.state.account
    if (!old?.tokens) throw new ApiError(401, 'unauthenticated', undefined)
    const { refresh } = old.tokens
    let account: Account
    try {
      account = accountOf(
        await this.request((options) => refreshAppSession({ refresh_token: refresh }, options), {
          timeout: refreshTimeoutMs,
        }),
      )
    } catch (error) {
      if (isSignedOut(error) && this.generation === generation) {
        const signedOut = { ...old, tokens: null }
        this.set({ account: signedOut })
        await store('account', signedOut).catch(() => {})
      }
      throw error
    }
    if (this.generation === generation) {
      // Stored before use, so that a crash cannot leave only the used-up token behind.
      await store('account', account).catch(() => {})
      if (this.generation === generation) this.set({ account })
    }
    return account.tokens!
  }

  /**
   * Looks whether the server answers, still accepts this version, and how much is unsent.
   * If a newer check starts meanwhile, this one ends with it.
   */
  check(): Promise<void> {
    this.latestCheck = this.runCheck()
    return this.latestCheck
  }

  private async runCheck(): Promise<void> {
    const { server } = this.state
    if (server === null) return
    const checking = ++this.checking
    const [result, unsent] = await Promise.all([
      readMeta(server.url, { diagnose: false }),
      unsentWork.count().catch(() => this.state.unsent),
    ])
    if (this.checking !== checking) return this.latestCheck
    if (this.state.server?.url !== server.url) return
    if ('problem' in result) {
      this.set({ connection: 'offline', unsent })
      return
    }
    const { organization_name: organizationName, minimum_app_version: minimum } = result.meta
    this.set({ connection: 'connected', unsent, updateRequired: isOlder(appVersion, minimum) })
    if (organizationName !== '' && organizationName !== server.organizationName) {
      const renamed = { ...server, organizationName }
      this.set({ server: renamed })
      await store('server', renamed)
    }
  }

  /** Runs when the app opens or comes back. Also finds out if an admin signed this phone out. */
  async resume(): Promise<void> {
    await this.check()
    if (this.state.connection !== 'connected' || !this.state.account?.tokens) return
    const { generation } = this
    const answer = await this.authorized((options) => getSession(options)).catch(() => null)
    const { account } = this.state
    // New tokens come with the user too, and what is stored now could replace them with used ones.
    if (answer === null || account === null || this.generation !== generation || this.refreshing !== null) return
    const updated = { ...account, user: userOf(answer.user) }
    if (JSON.stringify(updated.user) === JSON.stringify(account.user)) return
    this.set({ account: updated })
    await store('account', updated).catch(() => {})
  }

  /** Never sends anything, such as a token, to a server that replaced the current one. */
  private async request<R extends Reply>(
    request: (options: RequestInit) => Promise<R>,
    options?: SendOptions,
  ): Promise<Success<R>> {
    const { server } = this.state
    if (server === null || getServerUrl() !== server.url) throw new NoAnswerError('The server changed')
    return send(request, options)
  }
}

const userOf = ({ id, name, email, roles }: User) => ({ id, name, email, roles })

/** Only decides what the app shows. The server checks the role with each request. */
export const isAdmin = ({ account }: State) => account?.user.roles?.includes('admin') ?? false

function accountOf({ user, access_token, refresh_token }: AppSession): Account {
  return {
    user: userOf(user),
    tokens: { access: access_token, refresh: refresh_token },
  }
}

function isSignedOut(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401 && error.code === 'unauthenticated'
}
