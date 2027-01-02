// SPDX-License-Identifier: Apache-2.0
import { reportCrash, reportPhone } from '../../api/client.gen'
import { deleteCrash, onCrash, savedCrashes, setCrashPlace } from '../crashes'
import type { Fleet } from '../fleet/fleet'
import { appVersion, deviceName, platform, type Session } from '../session/session'
import { loadHeld, phoneId } from './outbox'
import { refusalOf } from './queue'

/** Waits this long after a change, because most signed work is sent a moment later. */
const pauseMs = 3_000
/** While the app is open, the server hears from the phone at least this often. */
const repeatMs = 60 * 60_000
const retryMs = 5 * 60_000

/**
 * Tells the server what this phone still holds, and about crashes. Unlike the queue, it also does so
 * when the app is too old to send anything, because the work is then stuck here.
 */
export class Reporter {
  private stopped = true
  private timer: ReturnType<typeof setTimeout> | undefined
  private timerAt = 0
  private running = false
  private url: string | null = null
  /** The fleet's revision at the last look. Nothing that the phone holds has changed since. */
  private revision = -1
  /** What the server was told last, without the time. */
  private told: string | null = null
  private nextAt = 0
  private failedAt: number | null = null
  private crashed = true

  constructor(
    private readonly session: Session,
    private readonly fleet: Fleet,
  ) {}

  /** Follows the session and the phone's database until the returned function is called. */
  start(): () => void {
    this.stopped = false
    const stops = [
      this.session.subscribe(() => this.follow()),
      this.fleet.subscribe(() => this.follow()),
      onCrash(() => {
        this.crashed = true
        this.follow()
      }),
    ]
    this.follow()
    return () => {
      for (const stop of stops) stop()
      this.stopped = true
      clearTimeout(this.timer)
      this.timer = undefined
    }
  }

  /** Tells the server again, although nothing may have changed, such as when the app is opened. */
  repeat(): void {
    this.nextAt = 0
    this.failedAt = null
    this.follow()
  }

  private follow(): void {
    const { loaded, server } = this.session.getState()
    if (!loaded) return
    const url = server?.url ?? null
    if (url !== this.url) this.changeServer(url)
    if (this.stopped || this.running) return
    const now = Date.now()
    const wait = this.wait(now)
    if (wait === null) return
    const delay = Math.max(wait, pauseMs)
    if (this.timer !== undefined && this.timerAt <= now + delay) return
    clearTimeout(this.timer)
    this.timerAt = now + delay
    this.timer = setTimeout(() => {
      this.timer = undefined
      void this.run()
    }, delay)
  }

  private changeServer(url: string | null): void {
    // A crash belongs to the server that the phone was connected to.
    if (this.url !== null) for (const id of savedCrashes().keys()) deleteCrash(id)
    this.url = url
    this.revision = -1
    this.told = null
    this.repeatAt(0)
    setCrashPlace({ server: url })
  }

  private repeatAt(time: number): void {
    this.nextAt = time
    this.failedAt = null
  }

  /** How long until there is something to tell. Null if the server cannot be told now. */
  private wait(now: number): number | null {
    const { server, senders, connection } = this.session.getState()
    if (server === null || connection !== 'connected' || senders.length === 0) return null
    // A clock that was set back must not stop this.
    if (this.failedAt !== null && now >= this.failedAt && now < this.failedAt + retryMs) return this.failedAt + retryMs - now
    if (this.crashed || this.fleet.getState().revision !== this.revision || this.isLong(now)) return 0
    return this.nextAt - now
  }

  private isLong(now: number): boolean {
    return now >= this.nextAt || now < this.nextAt - repeatMs
  }

  private async run(): Promise<void> {
    if (this.stopped) return
    // The timer may have been set before the connection was lost.
    if (this.wait(Date.now()) !== 0) return this.follow()
    this.running = true
    const { url } = this
    // One must not keep the other from getting through.
    const results = await Promise.allSettled([this.tell(url), this.sendCrashes(url)])
    if (this.url === url && results.some(({ status }) => status === 'rejected')) this.failedAt = Date.now()
    this.running = false
    this.follow()
  }

  private get sender(): string | undefined {
    return this.session.getState().senders[0]
  }

  private check(url: string | null): void {
    if (this.stopped || this.url !== url) throw new Error('The server changed')
  }

  private async tell(url: string | null): Promise<void> {
    const { revision } = this.fleet.getState()
    const unsent = (await this.fleet.read(loadHeld)) ?? []
    const id = await this.fleet.read(phoneId)
    this.check(url)
    if (id === null) throw new Error('The database cannot be read')
    const report = { name: deviceName(), app_version: appVersion, platform, unsent }
    const text = JSON.stringify(report)
    if (text !== this.told || this.isLong(Date.now())) {
      await this.session.authorized((options) => reportPhone(id, { ...report, phone_time_at_sync: new Date().toISOString() }, options), {
        as: this.sender,
      })
      this.check(url)
      this.told = text
      this.repeatAt(Date.now() + repeatMs)
    }
    this.revision = revision
  }

  private async sendCrashes(url: string | null): Promise<void> {
    this.crashed = false
    try {
      const phone_id = (await this.fleet.read(phoneId)) ?? undefined
      for (const [id, { server, report }] of savedCrashes()) {
        this.check(url)
        if (server === null || server === url) {
          try {
            await this.session.authorized(
              (options) => reportCrash(id, { ...report, phone_id, phone_time_at_sync: new Date().toISOString() }, options),
              { as: this.sender },
            )
          } catch (error) {
            // What the server refuses for good would otherwise stay forever.
            if (refusalOf(error) === null) throw error
          }
        }
        deleteCrash(id)
      }
    } catch (error) {
      this.crashed = true
      throw error
    }
  }
}
