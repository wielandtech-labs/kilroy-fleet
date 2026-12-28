// SPDX-License-Identifier: Apache-2.0
import { getSyncReference, type SyncReference } from '../../api/client.gen'
import type { Session } from '../session/session'
import { FleetDatabase, type FleetSummary } from './database'

export interface FleetState extends FleetSummary {
  /** Whether the phone's database has been read. */
  loaded: boolean
  syncing: boolean
  /** The latest sync did not finish. What earlier ones saved is still there. */
  failed: boolean
  /** Goes up when something in the phone's database changed. Read it again then. */
  revision: number
}

const nothing = { loaded: false, vehicles: 0, syncedAt: null, syncing: false, failed: false }

/** One page can be a few hundred kilobytes, and yards have slow connections. */
const pageTimeoutMs = 60_000

/** The wait before a failed sync is tried again. It doubles with each failure in a row. */
const firstRetryMs = 30_000
const lastRetryMs = 16 * 60_000

/** Keeps a copy of the fleet on the phone, and brings it up to date. */
export class Fleet {
  private state: FleetState = { ...nothing, revision: 0 }
  private listeners = new Set<() => void>()
  private url: string | null = null
  private ready = false
  private database: Promise<FleetDatabase> | null = null
  private running: { user: string; done: Promise<void> } | null = null
  /** Goes up when the server changes or this stops, so that an old download is not saved. */
  private generation = 0
  private retry: ReturnType<typeof setTimeout> | undefined
  private retryMs = firstRetryMs
  private writing: Promise<void> = Promise.resolve()

  constructor(private readonly session: Session) {}

  getState = (): FleetState => this.state

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private set(change: Partial<FleetState>) {
    this.state = { ...this.state, ...change }
    for (const listener of this.listeners) listener()
  }

  /** Follows the session until the returned function is called. */
  start(): () => void {
    this.follow()
    const unsubscribe = this.session.subscribe(() => this.follow())
    return () => {
      unsubscribe()
      // A sync that is still running then ends without a trace.
      this.generation++
      this.ready = false
      this.running = null
      clearTimeout(this.retry)
    }
  }

  /** Syncs once the server answers and someone is signed in, such as when the app was opened. */
  private follow() {
    const { server, account, connection } = this.session.getState()
    const url = server?.url ?? null
    if (url !== this.url) this.changeServer(url)
    const ready = url !== null && !!account?.tokens && connection === 'connected'
    if (ready === this.ready) return
    this.ready = ready
    if (ready) void this.sync()
  }

  private changeServer(url: string | null) {
    const left = this.database
    this.generation++
    clearTimeout(this.retry)
    this.url = url
    this.ready = false
    this.running = null
    this.retryMs = firstRetryMs
    this.database = null
    this.set({ ...nothing, revision: this.state.revision + 1 })
    // The phone should not go on holding a fleet that it has left.
    if (left !== null) void this.inTurn(async () => (await left).clear()).catch(() => {})
    if (url !== null) void this.load(url).catch(() => {})
  }

  private open(url: string): Promise<FleetDatabase> {
    if (this.database !== null) return this.database
    const opening = FleetDatabase.open(url)
    this.database = opening
    opening.catch(() => {
      if (this.database === opening) this.database = null
    })
    return opening
  }

  private async load(url: string): Promise<void> {
    const database = await this.open(url)
    const summary = await database.summary()
    if (this.url === url) this.set({ ...summary, loaded: true, revision: this.state.revision + 1 })
  }

  /** Reads from the phone's database of this server, or gives null without a server. */
  async read<T>(task: (database: FleetDatabase) => Promise<T>): Promise<T | null> {
    return this.url === null ? null : task(await this.open(this.url))
  }

  /**
   * Changes the phone's database, and tells the screens. Changes are made one after another, so
   * that the last thing that a driver typed or pressed is what stays. `silent` is for what no
   * screen shows.
   */
  write(task: (database: FleetDatabase) => Promise<void>, { silent = false } = {}): Promise<void> {
    const url = this.url
    return this.inTurn(async () => {
      if (url === null || this.url !== url) throw new Error('The server changed')
      await task(await this.open(url))
      if (!silent) this.set({ revision: this.state.revision + 1 })
    })
  }

  /** Waits for every earlier change, also that of a sync. SQLite lets only one connection write. */
  private inTurn(change: () => Promise<void>): Promise<void> {
    const changed = this.writing.then(change)
    this.writing = changed.catch(() => {})
    return changed
  }

  /** Gets what has changed. If a sync is already running for this driver, waits for it instead. */
  sync(): Promise<void> {
    const { server, account } = this.session.getState()
    if (server === null || !account?.tokens) return Promise.resolve()
    const user = account.user.id
    if (this.running?.user === user) return this.running.done
    const running = { user, done: this.run(server.url, user) }
    this.running = running
    return running.done.finally(() => {
      if (this.running === running) this.running = null
    })
  }

  private async run(url: string, user: string): Promise<void> {
    const generation = this.generation
    const current = () => this.generation === generation && this.session.getState().account?.user.id === user
    clearTimeout(this.retry)
    this.set({ syncing: true })
    try {
      const database = await this.open(url)
      const sent = await database.sentReports()
      const pages = await this.download(await database.cursor())
      if (!current()) return
      await this.inTurn(async () => {
        if (current()) await database.apply(pages, new Date(), sent)
      })
      const summary = await database.summary()
      if (!current()) return
      this.retryMs = firstRetryMs
      this.set({ ...summary, loaded: true, syncing: false, failed: false, revision: this.state.revision + 1 })
    } catch {
      if (!current()) return
      this.set({ syncing: false, failed: true })
      // Without a connection, `follow` syncs as soon as there is one.
      this.retry = setTimeout(() => this.ready && void this.sync(), this.retryMs)
      this.retryMs = Math.min(this.retryMs * 2, lastRetryMs)
    }
  }

  private async download(cursor: string | undefined): Promise<SyncReference[]> {
    const pages: SyncReference[] = []
    let page: SyncReference
    do {
      const from = cursor
      page = await this.session.authorized((options) => getSyncReference({ cursor: from }, options), {
        timeout: pageTimeoutMs,
      })
      pages.push(page)
      cursor = page.cursor
    } while (page.more)
    return pages
  }
}
