// SPDX-License-Identifier: Apache-2.0
import Constants from 'expo-constants'
import { Platform } from 'react-native'
import {
  enrollPhone,
  getSession,
  getStartWorkAccountSignInUrl,
  refreshAppSession,
  signInApp,
  signInPin,
  signInWorkAccount,
  signOut,
  type AppSession,
  type Role,
  type User,
} from '../../api/client.gen'
import { getServerUrl, setServerUrl } from '../../api/server'
import { readMeta, type ServerProblem } from '../server/meta'
import { ApiError, NoAnswerError, send, type Reply, type SendOptions, type Success } from '../server/send'
import { isOlder } from '../server/version'
import { acceptsOffline, matchesPin, OfflinePinError, pinCheck, type PinCheck } from './pin'
import { forgetEarlierInstallation, load, store, type DriverName } from './storage'
import { newVerifier, WorkAccountError } from './workAccount'

export const appVersion = Constants.expoConfig?.version ?? '0.0.0'
/** The phone's system and its version, such as `android 36`. */
export const platform = `${Platform.OS} ${Platform.Version}`

export interface Server {
  url: string
  organizationName: string
  /** Whether the server offers a sign-in with a work account. An earlier version of the app did not keep it. */
  workAccounts?: boolean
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
  /** The driver code of someone who signed in with a PIN. */
  code?: string
  /** What the phone needs to accept the PIN without a connection. */
  pin?: PinCheck
}

/**
 * Where an account is stored. There is one place for whoever signs in with a password or a work
 * account, and one for each driver with a PIN. Those drivers share the phone, so their accounts
 * stay when they sign out, to send their work and to let them in without a connection.
 */
type Slot = 'account' | DriverName

/** What the phone keeps for the drivers who share it. */
interface Phone {
  /** Proves that an admin set this phone up for PINs. Null if nobody did, or if an admin took that back. */
  secret: string | null
  drivers: DriverName[]
  /** The driver who is signed in. Null if it is someone without a PIN, or nobody. */
  active: DriverName | null
}

const noPhone: Phone = { secret: null, drivers: [], active: null }

export interface State {
  loaded: boolean
  server: Server | null
  /** A server that answered, but that the driver has not confirmed yet. */
  proposed: Server | null
  /** Who uses the phone. */
  account: Account | null
  /** The IDs of everyone whose work this phone can send. Whoever uses the phone comes first. */
  senders: string[]
  /** Whether drivers can sign in here with a PIN. */
  pinsWork: boolean
  updateRequired: boolean
  connection: 'unknown' | 'connected' | 'offline'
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
    senders: [],
    pinsWork: false,
    updateRequired: false,
    connection: 'unknown',
  }
  private phone: Phone = noPhone
  /** Change this and store it without a wait in between. The stored accounts then always follow these. */
  private readonly accounts = new Map<Slot, Account>()
  private listeners = new Set<() => void>()
  /** Changes with every sign-in and sign-out of an account, so that an old request cannot touch a new session. */
  private readonly generations = new Map<Slot, number>()
  private lastGeneration = 0
  private readonly refreshing = new Map<Slot, Promise<Tokens>>()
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

  private get activeSlot(): Slot {
    return this.phone.active ?? 'account'
  }

  /** Shows the accounts as they are now. */
  private showAccounts(change: Partial<State> = {}) {
    const active = this.accounts.get(this.activeSlot) ?? null
    const all = active === null ? [...this.accounts.values()] : [active, ...this.accounts.values()]
    const senders = [...new Set(all.filter(({ tokens }) => tokens !== null).map(({ user }) => user.id))]
    this.set({ ...change, account: active, senders, pinsWork: this.phone.secret !== null })
  }

  /** Makes requests that are on their way for the earlier session of an account end without a trace. */
  private endRequests(slot: Slot): void {
    this.generations.set(slot, ++this.lastGeneration)
    this.refreshing.delete(slot)
  }

  private async savePhone(change: Partial<Phone>): Promise<void> {
    this.phone = { ...this.phone, ...change }
    await store('phone', this.phone)
  }

  async load(): Promise<void> {
    const safe = await forgetEarlierInstallation()
    const server = safe ? await load<Server>('server') : null
    if (server !== null) {
      setServerUrl(server.url)
      this.phone = (await load<Phone>('phone')) ?? noPhone
      for (const slot of ['account', ...this.phone.drivers] as Slot[]) {
        const account = await load<Account>(slot)
        if (account !== null) this.accounts.set(slot, account)
      }
    }
    this.showAccounts({ loaded: true, server })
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
    const { organization_name: organizationName, minimum_app_version: minimum, work_accounts: workAccounts } = result.meta
    if (isOlder(appVersion, minimum)) {
      this.set({ updateRequired: true })
      return 'stopped'
    }
    if (organizationName === '') return 'not_set_up'
    this.set({ proposed: { url, organizationName, workAccounts } })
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
    const slots: Slot[] = ['account', ...this.phone.drivers]
    for (const slot of slots) this.endRequests(slot)
    // The list goes after what it lists, so that nothing stays behind if this fails halfway.
    for (const name of [...slots, 'pending', 'phone', 'server'] as const) await store(name, null)
    this.phone = noPhone
    this.accounts.clear()
    this.showAccounts({ server: null, proposed: null, updateRequired: false, connection: 'unknown' })
  }

  /** Lets someone use the phone. Whoever used it before stays only if they have a PIN and a session. */
  private async enter(slot: Slot, account: Account, change: Partial<State> = {}): Promise<void> {
    const before = this.activeSlot
    const active = slot === 'account' ? null : slot
    // The list comes first, because a new installation deletes only what is on it.
    if (active !== null && !this.phone.drivers.includes(active)) await this.savePhone({ drivers: [...this.phone.drivers, active] })
    const earlier = this.accounts.get(slot)
    this.accounts.set(slot, account)
    try {
      await store(slot, account)
    } catch (error) {
      if (earlier === undefined) this.accounts.delete(slot)
      else this.accounts.set(slot, earlier)
      throw error
    }
    if (this.phone.active !== active) await this.savePhone({ active })
    this.showAccounts(change)
    if (before !== slot && !this.accounts.get(before)?.tokens) await this.remove(before)
  }

  /** Forgets an account. Unsent work is in the database, and waits there for its driver. */
  private async remove(slot: Slot): Promise<void> {
    this.endRequests(slot)
    this.accounts.delete(slot)
    await store(slot, null)
    if (this.phone.drivers.some((driver) => driver === slot)) {
      await this.savePhone({ drivers: this.phone.drivers.filter((driver) => driver !== slot) })
    }
  }

  async signIn(email: string, password: string): Promise<void> {
    const reply = await this.request((options) => signInApp({ email, password, device_name: deviceName() }, options))
    this.endRequests('account')
    await this.enter('account', accountOf(reply), { connection: 'connected' })
  }

  /** Begins a sign-in with a work account. Returns the address to open in the browser. */
  async startWorkAccount(): Promise<string> {
    const { verifier, challenge } = await newVerifier()
    // The phone can close the app while the browser is open.
    await store('pending', { verifier })
    return getStartWorkAccountSignInUrl({ app_challenge: challenge })
  }

  /** Ends it with what the browser brought back. Does nothing if that was already used, or if nobody asked for it. */
  async finishWorkAccount({ code, problem }: { code?: string; problem?: string }): Promise<void> {
    const pending = await load<{ verifier: string }>('pending')
    if (pending === null) return
    await store('pending', null)
    if (code === undefined) throw new WorkAccountError(problem ?? 'failed')
    const { verifier } = pending
    const reply = await this.request((options) => signInWorkAccount({ code, verifier, device_name: deviceName() }, options))
    this.endRequests('account')
    await this.enter('account', accountOf(reply), { connection: 'connected' })
  }

  /** Lets drivers sign in on this phone with a PIN. Only an admin can do this. */
  async setUpPins(name: string): Promise<void> {
    const { phone_secret: secret } = await this.authorized((options) => enrollPhone({ name }, options))
    await this.savePhone({ secret })
    this.showAccounts()
  }

  /** Signs a driver in with a PIN. The server decides, and the phone only if it gets no answer. */
  async signInWithPin(typedCode: string, pin: string, newPin?: string): Promise<void> {
    const { secret } = this.phone
    if (secret === null) throw new ApiError(403, 'phone_not_enrolled', undefined)
    const code = typedCode.trim().toUpperCase()
    let reply: AppSession
    try {
      reply = await this.request((options) => signInPin({ phone_secret: secret, driver_code: code, pin, new_pin: newPin }, options))
    } catch (error) {
      if (isNoAnswer(error)) {
        if (newPin !== undefined) throw error
        return this.enterOffline(code, pin)
      }
      await this.forgetRefusedPin(error, code, pin)
      throw error
    }
    const slot: Slot = `driver.${reply.user.id}`
    const check = await pinCheck(newPin ?? pin, reply.pin_offline_days ?? 0)
    this.endRequests(slot)
    await this.enter(slot, { ...accountOf(reply), code, pin: check }, { connection: 'connected' })
  }

  private driverWith(code: string): [Slot, Account & { pin: PinCheck }] | undefined {
    for (const [slot, account] of this.accounts) {
      if (account.code === code && account.pin !== undefined && account.tokens !== null) return [slot, { ...account, pin: account.pin }]
    }
    return undefined
  }

  private async enterOffline(code: string, pin: string): Promise<void> {
    const found = this.driverWith(code)
    if (found === undefined || !acceptsOffline(found[1].pin)) throw new OfflinePinError('needs_connection')
    const [slot, account] = found
    // Counted before the PIN is compared, so that closing the app does not give another try.
    await this.update(slot, { pin: { ...account.pin, failures: account.pin.failures + 1 } })
    if (!(await matchesPin(account.pin, pin))) throw new OfflinePinError('wrong')
    const latest = this.accounts.get(slot)
    if (!latest?.tokens) throw new OfflinePinError('needs_connection')
    await this.enter(slot, { ...latest, pin: { ...account.pin, failures: 0 } })
  }

  /** The server's word counts: a PIN that it refuses must not work without a connection either. */
  private async forgetRefusedPin(error: unknown, code: string, pin: string): Promise<void> {
    if (!(error instanceof ApiError)) return
    if (error.code === 'phone_not_enrolled') {
      for (const slot of this.accounts.keys()) await this.update(slot, { pin: undefined })
      await this.savePhone({ secret: null })
      this.showAccounts()
      return
    }
    if (error.status !== 403) return
    const found = this.driverWith(code)
    if (found === undefined) return
    // An admin gave the driver a new PIN, so the one that the phone knows is no longer theirs.
    const isReplaced = error.code === 'pin_change_needed' || error.code === 'pin_expired'
    if (isReplaced || (await matchesPin(found[1].pin, pin))) await this.update(found[0], { pin: undefined })
  }

  /** Changes part of an account that is still there. */
  private async update(slot: Slot, change: Partial<Account>): Promise<void> {
    const account = this.accounts.get(slot)
    if (account === undefined) return
    const updated = { ...account, ...change }
    this.accounts.set(slot, updated)
    await store(slot, updated)
  }

  /**
   * Signs out on this phone at once. The session of a driver with a PIN goes on out of sight, to
   * send their work. For others the server ends it, if it can be reached.
   */
  async signOut(): Promise<void> {
    if (this.phone.active !== null) {
      await this.savePhone({ active: null })
      this.showAccounts()
      return
    }
    const { account } = this.state
    const refreshing = this.refreshing.get('account')
    await this.remove('account')
    this.showAccounts()
    if (account?.tokens) void this.endSession(account.tokens, refreshing).catch(() => {})
  }

  private async endSession(tokens: Tokens, refreshing: Promise<Tokens> | undefined): Promise<void> {
    const latest = refreshing === undefined ? tokens : await refreshing
    try {
      await this.request(signOut, { token: latest.access })
    } catch (error) {
      if (!isSignedOut(error)) throw error
      const renewed = await this.request((options) => refreshAppSession({ refresh_token: latest.refresh }, options))
      await this.request(signOut, { token: renewed.access_token })
    }
  }

  /** Finds the session to use for a user. The one that is in use comes first. */
  private slotOf(user: string): Slot | undefined {
    const slots: Slot[] = [this.activeSlot, ...this.accounts.keys()]
    return slots.find((slot) => {
      const account = this.accounts.get(slot)
      return account?.user.id === user && account.tokens !== null
    })
  }

  /**
   * Sends a request as the signed-in user, or as another of the `senders`. Gets new tokens first if
   * the old ones have expired.
   */
  async authorized<R extends Reply>(
    request: (options: RequestInit) => Promise<R>,
    { timeout, as }: Pick<SendOptions, 'timeout'> & { as?: string } = {},
  ): Promise<Success<R>> {
    const slot = as === undefined ? this.activeSlot : this.slotOf(as)
    const used = slot && this.accounts.get(slot)?.tokens
    if (!slot || !used) throw new ApiError(401, 'unauthenticated', undefined)
    const generation = this.generations.get(slot)
    try {
      return await this.request(request, { token: used.access, timeout })
    } catch (error) {
      if (!isSignedOut(error) || this.generations.get(slot) !== generation) throw error
    }
    const current = this.accounts.get(slot)?.tokens
    // Another request may have fetched new tokens in the meantime.
    const tokens = current && current !== used ? current : await this.refresh(slot)
    if (this.generations.get(slot) !== generation) throw new ApiError(401, 'unauthenticated', undefined)
    return this.request(request, { token: tokens.access, timeout })
  }

  /** Gets new tokens, one request at a time: using a refresh token twice signs the phone out. */
  private refresh(slot: Slot): Promise<Tokens> {
    const running = this.refreshing.get(slot)
    if (running !== undefined) return running
    const refreshing = this.renewTokens(slot).finally(() => {
      if (this.refreshing.get(slot) === refreshing) this.refreshing.delete(slot)
    })
    this.refreshing.set(slot, refreshing)
    return refreshing
  }

  private async renewTokens(slot: Slot): Promise<Tokens> {
    const generation = this.generations.get(slot)
    const isCurrent = () => this.generations.get(slot) === generation
    const old = this.accounts.get(slot)
    if (!old?.tokens) throw new ApiError(401, 'unauthenticated', undefined)
    const { refresh } = old.tokens
    let reply: AppSession
    try {
      reply = await this.request((options) => refreshAppSession({ refresh_token: refresh }, options), { timeout: refreshTimeoutMs })
    } catch (error) {
      if (isSignedOut(error) && isCurrent()) await this.endedByServer(slot)
      throw error
    }
    const { user, tokens } = accountOf(reply)
    if (isCurrent()) {
      // What else is known about the account can have changed during the request.
      const latest = this.accounts.get(slot)!
      const pin = latest.pin && { ...latest.pin, offlineDays: reply.pin_offline_days ?? latest.pin.offlineDays }
      const account = { ...latest, user, tokens, pin }
      this.accounts.set(slot, account)
      // Stored before use, so that a crash cannot leave only the used-up token behind.
      await store(slot, account).catch(() => {})
      if (isCurrent()) this.showAccounts()
    }
    return tokens!
  }

  private async endedByServer(slot: Slot): Promise<void> {
    const account = this.accounts.get(slot)!
    if (slot === this.activeSlot) {
      const signedOut = { ...account, tokens: null, pin: undefined }
      this.accounts.set(slot, signedOut)
      this.showAccounts()
      await store(slot, signedOut).catch(() => {})
    } else {
      const removed = this.remove(slot)
      this.showAccounts()
      await removed.catch(() => {})
    }
  }

  /**
   * Looks whether the server answers, and still accepts this version.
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
    const result = await readMeta(server.url, { diagnose: false })
    if (this.checking !== checking) return this.latestCheck
    if (this.state.server?.url !== server.url) return
    if ('problem' in result) {
      this.set({ connection: 'offline' })
      return
    }
    const { organization_name: organizationName, minimum_app_version: minimum, work_accounts: workAccounts } = result.meta
    this.set({ connection: 'connected', updateRequired: isOlder(appVersion, minimum) })
    if (organizationName !== '' && (organizationName !== server.organizationName || workAccounts !== server.workAccounts)) {
      const changed = { ...server, organizationName, workAccounts }
      this.set({ server: changed })
      await store('server', changed)
    }
  }

  /** Runs when the app opens or comes back. Also finds out if an admin signed this phone out. */
  async resume(): Promise<void> {
    await this.check()
    if (this.state.connection !== 'connected' || !this.state.account?.tokens) return
    const slot = this.activeSlot
    const generation = this.generations.get(slot)
    const answer = await this.authorized((options) => getSession(options)).catch(() => null)
    const account = this.accounts.get(slot)
    // New tokens come with the user too, and what is stored now could replace them with used ones.
    if (answer === null || !account || this.generations.get(slot) !== generation || this.refreshing.has(slot)) return
    const user = userOf(answer.user)
    if (JSON.stringify(user) === JSON.stringify(account.user)) return
    const stored = this.update(slot, { user })
    this.showAccounts()
    await stored.catch(() => {})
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

/** What an admin sees in the list of devices. */
export const deviceName = () => (Constants.deviceName ?? '').trim().slice(0, 200) || 'Phone'

const userOf = ({ id, name, email, roles }: User) => ({ id, name, email, roles })

/** Only decides what the app shows. The server checks the role with each request. */
export const isAdmin = ({ account }: State) => account?.user.roles?.includes('admin') ?? false

function accountOf({ user, access_token, refresh_token }: AppSession): Account {
  return {
    user: userOf(user),
    tokens: { access: access_token, refresh: refresh_token },
  }
}

/** Without a code, something in between answered, such as the sign-in page of a public network. */
function isNoAnswer(error: unknown): boolean {
  return error instanceof NoAnswerError || (error instanceof ApiError && (error.status >= 500 || error.code === undefined))
}

function isSignedOut(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401 && error.code === 'unauthenticated'
}
