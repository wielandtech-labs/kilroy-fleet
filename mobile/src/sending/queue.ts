// SPDX-License-Identifier: Apache-2.0
import { submitInspection, submitReportReview } from '../../api/client.gen'
import type { Fleet } from '../fleet/fleet'
import { deletePhotoFile, photoFile, sendPhoto } from '../photos/photos'
import { ApiError } from '../server/send'
import type { Session } from '../session/session'
import {
  finishedPhotos,
  forgetSent,
  itemState,
  loadOutbox,
  savePhotoResult,
  saveRefusal,
  saveSent,
  type OutboxItem,
  type OutboxPhoto,
  type Refusal,
} from './outbox'

export interface QueueState {
  /** The inspection or review that is being sent right now. */
  sending: string | null
}

/** The wait before the queue tries again. It doubles with each failure in a row. */
const firstRetryMs = 15_000
const lastRetryMs = 16 * 60_000

const recordTimeoutMs = 60_000

/** The server deletes a photo without a record after 7 days, so an old upload may not count any more. */
const photoFreshMs = 24 * 60 * 60_000

/**
 * After this many failures of a photo, its record goes first. The signal may be too weak for photos,
 * or a proxy may not let them through, and a reported defect is more urgent than its photo.
 */
const photoAttempts = 3

/** Asking again helps with these, although the server answered. */
const temporary = [401, 408, 425, 429]

/**
 * Whether an error is the server's final answer. Without a code, something in between answered, such
 * as the sign-in page of a public network.
 */
export function refusalOf(error: unknown): Refusal | null {
  if (!(error instanceof ApiError) || error.status < 400 || error.status >= 500 || temporary.includes(error.status)) return null
  // The photo was damaged on its way.
  if (error.code === 'hash_mismatch') return null
  if (error.code === undefined) return null
  return { status: error.status, code: error.code, detail: error.detail, at: new Date().toISOString() }
}

/** Runs a request. Returns why the server refused it for good, or null if it worked. */
async function outcome(request: () => Promise<unknown>): Promise<Refusal | null> {
  try {
    await request()
    return null
  } catch (error) {
    const refusal = refusalOf(error)
    if (refusal === null) throw error
    return refusal
  }
}

function needsSending(photo: OutboxPhoto, recordSent: boolean): boolean {
  if (photo.refusal !== null) return false
  if (photo.sentAt === null) return true
  const age = Date.now() - Date.parse(photo.sentAt)
  return !recordSent && (age < 0 || age > photoFreshMs)
}

/**
 * Sends signed inspections and reviews, one after another: first the photos, then the record. Everything is in
 * the phone's database, and the server ignores what it already has, so stopping at any moment is
 * fine. Everything goes out as the driver who signed it, also while another driver uses the phone. The work
 * of someone without a session on this phone waits until they sign in.
 */
export class Queue {
  private state: QueueState = { sending: null }
  private listeners = new Set<() => void>()
  /** Whose work can be sent now, as one text. Empty if nothing can. */
  private ready = ''
  private stopped = true
  private running: Promise<void> | null = null
  /** Something changed while the queue was running, so it has to look again. */
  private again = false
  private retry: ReturnType<typeof setTimeout> | undefined
  private retryMs = firstRetryMs
  /** How often each photo failed since the app was opened. */
  private readonly photoFailures = new Map<string, number>()

  constructor(
    private readonly session: Session,
    private readonly fleet: Fleet,
  ) {}

  getState = (): QueueState => this.state

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private setSending(sending: string | null) {
    if (this.state.sending === sending) return
    this.state = { sending }
    for (const listener of this.listeners) listener()
  }

  /** Follows the session until the returned function is called. Start the fleet first: its database is used. */
  start(): () => void {
    this.stopped = false
    this.follow()
    const unsubscribe = this.session.subscribe(() => this.follow())
    return () => {
      unsubscribe()
      this.stopped = true
      this.ready = ''
      clearTimeout(this.retry)
    }
  }

  /** Sends as soon as the server answers and someone has a session, and again when that is someone else. */
  private follow() {
    const { server, senders, connection, updateRequired } = this.session.getState()
    const ready = server !== null && connection === 'connected' && !updateRequired ? senders.join(' ') : ''
    if (ready === this.ready) return
    this.ready = ready
    clearTimeout(this.retry)
    this.retryMs = firstRetryMs
    if (ready !== '') void this.send()
  }

  /** Sends what is waiting, if the server can be reached. Never fails: what could not be sent stays. */
  send(): Promise<void> {
    if (this.ready === '') return Promise.resolve()
    if (this.running !== null) {
      this.again = true
      return this.running
    }
    this.running = this.run()
    return this.running
  }

  private async run(): Promise<void> {
    clearTimeout(this.retry)
    let failed = false
    let sent = false
    do {
      this.again = false
      failed = false
      const { server, senders } = this.session.getState()
      for (const user of senders) {
        const current = () => {
          const now = this.session.getState()
          return !this.stopped && now.server?.url === server?.url && now.senders.includes(user)
        }
        const result = await this.sendAll(user, current).catch(() => ({ failed: true, sent: false }))
        failed ||= result.failed
        sent ||= result.sent
        this.setSending(null)
      }
    } while (this.again && this.ready !== '')
    // At once, so that no call in between waits for a run that will not look again.
    this.running = null
    if (this.ready === '') return
    if (sent) {
      this.retryMs = firstRetryMs
      // The fleet data now has the defects from these inspections.
      void this.fleet.sync()
    }
    if (failed) {
      this.retry = setTimeout(() => void this.send(), this.retryMs)
      this.retryMs = Math.min(this.retryMs * 2, lastRetryMs)
    }
  }

  private async sendAll(user: string, current: () => boolean): Promise<{ failed: boolean; sent: boolean }> {
    const result = { failed: false, sent: false }
    const items = (await this.fleet.read((database) => loadOutbox(database, user))) ?? []
    // The oldest goes first. One that fails does not hold up the others.
    const waiting = items.filter((item) => itemState(item) === 'waiting').sort((a, b) => a.signedAt.localeCompare(b.signedAt))
    for (const item of waiting) {
      if (!current() || this.ready === '') return result
      this.setSending(item.id)
      try {
        await this.sendItem(item, user, current)
        result.sent = true
      } catch {
        result.failed = true
      }
    }
    if (current()) await this.cleanUp()
    return result
  }

  /**
   * Fails if something should be tried again. Checks `current` after every wait: the next request
   * would otherwise go to another server, or the result to its database.
   */
  private async sendItem(item: OutboxItem, user: string, current: () => boolean): Promise<void> {
    const check = () => {
      if (!current()) throw new Error('The session or the server changed')
    }
    let photoError: unknown
    for (const photo of item.photos) {
      if (!needsSending(photo, item.sentAt !== null)) continue
      try {
        const intact = await isIntact(photo)
        check()
        const refusal = intact
          ? await outcome(() => sendPhoto(this.session, photo, user))
          : { status: null, code: 'photo_damaged', at: new Date().toISOString() }
        check()
        await this.fleet.write((database) => savePhotoResult(database, photo.id, refusal))
      } catch (error) {
        const failures = (this.photoFailures.get(photo.id) ?? 0) + 1
        this.photoFailures.set(photo.id, failures)
        if (failures < photoAttempts) throw error
        photoError = error
      }
      check()
    }
    // A photo that was refused must not keep the report from arriving.
    if (item.sentAt === null) {
      const refusal = await outcome(() =>
        this.session.authorized((options) => submit(item, options), { timeout: recordTimeoutMs, as: user }),
      )
      check()
      await this.fleet.write((database) => (refusal === null ? saveSent(database, item) : saveRefusal(database, item.id, refusal)))
    }
    if (photoError !== undefined) throw photoError
  }

  private async cleanUp(): Promise<void> {
    const photos = (await this.fleet.read(finishedPhotos)) ?? []
    // The files go first: a file without a row would stay forever.
    for (const id of photos) deletePhotoFile(id)
    await this.fleet.write((database) => forgetSent(database, photos), { silent: true })
  }
}

async function submit(item: OutboxItem, options: RequestInit) {
  const phone_time_at_sync = new Date().toISOString()
  return item.kind === 'review'
    ? submitReportReview(item.id, { record: item.record, phone_time_at_sync }, options)
    : submitInspection(item.id, { record: item.record, phone_time_at_sync }, options)
}

async function isIntact({ id, sha256 }: OutboxPhoto): Promise<boolean> {
  const file = photoFile(id)
  return file.exists && (await file.digest('SHA-256')) === sha256
}
