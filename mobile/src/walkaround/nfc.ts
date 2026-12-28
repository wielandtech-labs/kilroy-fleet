// SPDX-License-Identifier: Apache-2.0
import { useEffect, useState } from 'react'
import { AppState, Platform } from 'react-native'
import NfcManager, { Ndef, NfcAdapter, NfcError, NfcEvents, NfcTech, type NdefRecord, type TagEvent } from 'react-native-nfc-manager'

/** `off` only exists on Android: an iPhone has no switch for NFC. */
export type NfcSetting = 'on' | 'off' | 'none'

async function readSetting(): Promise<NfcSetting> {
  try {
    if (!(await NfcManager.isSupported(NfcTech.Ndef))) return 'none'
    await NfcManager.start() // Android only reports that NFC was switched after this
    return (await NfcManager.isEnabled()) ? 'on' : 'off'
  } catch {
    return 'none'
  }
}

const watchers = new Set<() => void>()

/** Whether this phone can read tags now. Undefined until that is known. */
export function useNfcSetting(): NfcSetting | undefined {
  const [setting, setSetting] = useState<NfcSetting>()
  useEffect(() => {
    let wanted = true
    const check = () => void readSetting().then((found) => wanted && setSetting(found))
    check()
    watchers.add(check)
    NfcManager.setEventListener(NfcEvents.StateChanged, () => watchers.forEach((watcher) => watcher()))
    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') check()
    })
    return () => {
      wanted = false
      watchers.delete(check)
      subscription.remove()
    }
  }, [])
  return setting
}

/** Opens the page of Android's settings where NFC can be switched on. */
export const openNfcSettings = () => void NfcManager.goToNfcSetting().catch(() => {})

export type NfcEvent =
  /** `raw` is empty if the tag holds something else than a web address. */
  | { kind: 'read'; raw: string }
  /** Nothing is written on the tag. */
  | { kind: 'empty' }
  /** The tag was gone too early, or is not one that phones can read. */
  | { kind: 'lost' }
  /** The iPhone closed its scanning sheet: the driver canceled, or nothing was near for a minute. */
  | { kind: 'stopped' }
  /** The phone refuses to scan. */
  | { kind: 'broken' }

export interface Listening {
  /** Reports nothing more. An iPhone shows the message on its sheet while that closes. */
  stop: (end?: { message: string; failed?: boolean }) => void
}

/** Waits for tags until it is stopped, and reports each one. An iPhone shows a sheet with `prompt`. */
export function listen(prompt: string, onEvent: (event: NfcEvent) => void): Listening {
  return Platform.OS === 'ios' ? listenOnIphone(prompt, onEvent) : listenOnAndroid(onEvent)
}

function eventOf(records: NdefRecord[]): NfcEvent {
  const written = records.filter(({ tnf }) => tnf !== Ndef.TNF_EMPTY)
  if (written.length === 0) return { kind: 'empty' }
  const address = written.find((record) => Ndef.isType(record, Ndef.TNF_WELL_KNOWN, Ndef.RTD_URI))
  return { kind: 'read', raw: address === undefined ? '' : Ndef.uri.decodePayload(address.payload as unknown as Uint8Array) }
}

/** Android reads the tag before it reports it, so removing the tag later does no harm. */
function androidEvent({ ndefMessage, techTypes = [] }: TagEvent): NfcEvent {
  if (ndefMessage !== undefined) return eventOf(ndefMessage)
  return techTypes.some((tech) => /\.Ndef(Formatable)?$/.test(tech)) ? { kind: 'empty' } : { kind: 'lost' }
}

let current: ((tag: TagEvent) => void) | null = null

/**
 * From the first scan on, the app keeps all tags to itself while it is open. If it stopped after each
 * scan, a phone that is still at the tag would open the tag's web address in the browser.
 */
function listenOnAndroid(onEvent: (event: NfcEvent) => void): Listening {
  const onTag = (tag: TagEvent) => onEvent(androidEvent(tag))
  current = onTag
  NfcManager.setEventListener(NfcEvents.DiscoverTag, (tag) => current?.(tag))
  const readerModeFlags =
    NfcAdapter.FLAG_READER_NFC_A |
    NfcAdapter.FLAG_READER_NFC_B |
    NfcAdapter.FLAG_READER_NFC_F |
    NfcAdapter.FLAG_READER_NFC_V |
    NfcAdapter.FLAG_READER_NO_PLATFORM_SOUNDS // the app has its own, which also say if the tag is the right one
  NfcManager.registerTagEvent({ isReaderModeEnabled: true, readerModeFlags }).catch(() => {
    if (current === onTag) onEvent({ kind: 'broken' })
  })
  return {
    stop: () => {
      if (current === onTag) current = null
    },
  }
}

/** An iPhone refuses a second sheet while the first one closes. */
let closing: Promise<unknown> = Promise.resolve()

function listenOnIphone(prompt: string, onEvent: (event: NfcEvent) => void): Listening {
  const session = { wanted: true, open: false }
  const report = (event: NfcEvent) => {
    if (session.wanted) onEvent(event)
  }
  const run = async () => {
    await closing
    if (!session.wanted) return
    session.open = true
    let started = false
    try {
      await NfcManager.requestTechnology(NfcTech.Ndef, { alertMessage: prompt })
      started = true
      for (;;) {
        report(await readOnIphone())
        if (!session.wanted) return
        await NfcManager.restartTechnologyRequestIOS()
      }
    } catch (error) {
      session.open = false
      report({ kind: started || wasClosed(error) ? 'stopped' : 'broken' })
    }
  }
  void run()
  return {
    stop: (end) => {
      if (!session.wanted) return
      session.wanted = false
      if (session.open) closing = closeSheet(end).catch(() => {})
    },
  }
}

async function readOnIphone(): Promise<NfcEvent> {
  try {
    const tag = await NfcManager.ndefHandler.getNdefMessage()
    return eventOf(tag?.ndefMessage ?? [])
  } catch (error) {
    if (wasClosed(error)) throw error
    return { kind: error instanceof NfcError.ZeroLengthMessage ? 'empty' : 'lost' }
  }
}

async function closeSheet(end?: { message: string; failed?: boolean }): Promise<void> {
  if (end?.failed) return NfcManager.invalidateSessionWithErrorIOS(end.message)
  if (end !== undefined) await NfcManager.setAlertMessageIOS(end.message)
  return NfcManager.cancelTechnologyRequest()
}

const closed = [NfcError.UserCancel, NfcError.Timeout, NfcError.SessionInvalidated, NfcError.Unexpected, NfcError.SystemBusy]

const wasClosed = (error: unknown) => closed.some((kind) => error instanceof kind)
