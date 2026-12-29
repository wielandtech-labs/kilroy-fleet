// SPDX-License-Identifier: Apache-2.0
import { DeviceEventEmitter, NativeModules, Platform } from 'react-native'

interface TagRecord {
  tnf: number
  type: number[]
  payload: number[]
}

/** What is on a tag. A tag that is `gone` was removed before the phone had read it. */
type Content = TagRecord[] | 'gone'
type Callback = (error?: string | null, result?: unknown) => void

const bytes = (value: string) => [...Buffer.from(value)]

/** A tag with a web address, whose start is shortened as on a real tag. */
export const address = (value: string): TagRecord[] => {
  const start = value.startsWith('https://') ? 'https://' : ''
  return [{ tnf: 1, type: bytes('U'), payload: [start === '' ? 0 : 4, ...bytes(value.slice(start.length))] }]
}

/** The errors of an iPhone, as the native part of the library words them. */
export const canceled = 'NFCError:200,Session invalidated by user'
export const tagGone = 'NFCError:100,Tag connection lost'

/**
 * The native part of the NFC library, for a phone without NFC until a test gives it some. Like an
 * iPhone, it has a sheet that is open while it scans. Like Android, it reports every tag by itself.
 */
export class FakeNfc {
  setting: 'on' | 'off' | 'none' = 'none'
  /** What the sheet of an iPhone said, in order. */
  sheet: string[] = []
  readerMode = 0
  settingsOpened = 0
  /** Makes an iPhone refuse to open the sheet. */
  refusal: string | null = null
  private waiting: Callback | null = null
  private content: Content = []

  get isScanning() {
    return this.waiting !== null
  }

  /** The driver holds a tag to the phone. */
  tap(content: Content) {
    if (Platform.OS === 'android') {
      const techTypes = ['android.nfc.tech.IsoDep', 'android.nfc.tech.NfcA']
      const event = content === 'gone' ? { techTypes } : { techTypes: [...techTypes, 'android.nfc.tech.Ndef'], ndefMessage: content }
      DeviceEventEmitter.emit('NfcManagerDiscoverTag', event)
      return
    }
    this.content = content
    this.answer(null, 'Ndef')
  }

  /** The sheet of an iPhone closes, for example because the driver canceled. */
  close(error: string) {
    this.answer(error)
  }

  switchTo(setting: 'on' | 'off') {
    this.setting = setting
    DeviceEventEmitter.emit('NfcManagerStateChanged', { state: setting })
  }

  private answer(error: string | null, result?: unknown) {
    const { waiting } = this
    this.waiting = null
    waiting?.(error, result)
  }

  /** The functions that the library calls. */
  install() {
    NativeModules.NfcManager = {
      addListener: () => {},
      removeListeners: () => {},
      isSupported: (_tech: string, done: Callback) => done(null, this.setting !== 'none'),
      start: (done: Callback) => done(),
      isEnabled: (done: Callback) => done(null, this.setting === 'on'),
      goToNfcSetting: (done: Callback) => {
        this.settingsOpened++
        done(null, true)
      },
      registerTagEvent: ({ readerModeFlags }: { readerModeFlags: number }, done: Callback) => {
        this.readerMode = readerModeFlags
        done()
      },
      requestTechnology: (_techs: string[], { alertMessage }: { alertMessage: string }, done: Callback) => {
        if (this.refusal !== null) return done(this.refusal)
        this.sheet.push(alertMessage)
        this.waiting = done
      },
      restartTechnologyRequest: (done: Callback) => (this.waiting = done),
      getNdefMessage: (done: Callback) => (this.content === 'gone' ? done(tagGone) : done(null, { ndefMessage: this.content })),
      setAlertMessage: (message: string, done: Callback) => {
        this.sheet.push(message)
        done()
      },
      invalidateSessionWithError: (message: string, done: Callback) => {
        this.sheet.push(`Failed: ${message}`)
        this.close(canceled)
        done()
      },
      cancelTechnologyRequest: (done: Callback) => {
        this.close(canceled)
        done()
      },
    }
  }
}

/** The phone that the tests run on. Each test starts with a phone without NFC. */
export const nfc = new FakeNfc()
