// SPDX-License-Identifier: Apache-2.0
import { useIsFocused } from 'expo-router'
import type { ComponentType } from 'react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { ActivityIndicator, Platform } from 'react-native'
import { QrCamera } from '../components/QrCamera'
import { prepareSignals, signal } from '../components/signal'
import { useColors } from '../components/theme'
import { Button, Paragraph, Problem } from '../components/ui'
import { text } from '../text'
import { listen, openNfcSettings, useNfcSetting, type Listening, type NfcEvent } from './nfc'
import { hasCode } from './tags'
import type { TagReading } from './walkaround'

export interface ZoneScannerProps {
  /** Which tag to hold the phone against. */
  hold: string
  /** Which QR code to point the camera at. */
  aim: string
  /** What the driver can do instead, if the phone does not let the app use the camera. */
  why: string
  /** Called once. To read another tag, show the scanner again. */
  onRead: (reading: TagReading) => void
}

/**
 * A way to read the tag of a zone. It only says what it read, and not whether the tag is the right
 * one, so that the screens work the same for each kind of tag. Nothing else makes a `TagReading`:
 * a link or a text that was typed must never count as a scan. The one exception, fake-scanner/, is only
 * in the app for the end-to-end test.
 */
export type ZoneScanner = ComponentType<ZoneScannerProps>

/** Passes on the first reading only. Phones read a tag or a code many times. */
function useOnce(onRead: (reading: TagReading) => void) {
  const done = useRef(false)
  return (reading: TagReading) => {
    if (done.current) return
    done.current = true
    onRead(reading)
  }
}

/** Reads the QR code that is printed on a tag. */
const QrScanner: ZoneScanner = ({ aim, why, onRead }) => {
  const once = useOnce(onRead)
  useEffect(prepareSignals, [])
  return (
    <>
      <Paragraph>{aim}</Paragraph>
      <QrCamera why={why} onCode={(raw) => once({ method: 'qr', raw, phoneTime: new Date() })} />
    </>
  )
}

/** Failed readings of one tap follow each other faster than this. */
const oneTapMs = 1500
const maxFailures = 2

/** Reads the chip of a tag. After two failed tries it offers the QR code. */
function NfcScanner({ hold, onRead, onQr }: Pick<ZoneScannerProps, 'hold' | 'onRead'> & { onQr: () => void }) {
  const once = useOnce(onRead)
  // Screens below the current one stay in memory, and must not take its tags.
  const focused = useIsFocused()
  const [problem, setProblem] = useState<string | null>(null)
  const [offerQr, setOfferQr] = useState(false)
  /** Whether an iPhone has closed its sheet, so that the driver has to open it again. */
  const [stopped, setStopped] = useState(false)
  const failures = useRef({ count: 0, last: 0 })

  const onEvent = useEffectEvent((event: NfcEvent, listening: Listening) => {
    if (event.kind === 'read') {
      const { raw } = event
      listening.stop({ message: text('nfc.read') })
      return once({ method: hasCode(raw) ? 'nfc_secure' : 'nfc_plain', raw, phoneTime: new Date() })
    }
    if (event.kind === 'stopped') return setStopped(true)
    if (event.kind === 'broken') {
      setProblem(text('nfc.broken'))
      setOfferQr(true)
      return setStopped(true)
    }
    const now = Date.now()
    if (failures.current.count > 0 && now - failures.current.last < oneTapMs) return
    failures.current = { count: failures.current.count + 1, last: now }
    signal('bad')
    setProblem(text(`nfc.${event.kind}`))
    if (failures.current.count < maxFailures) return
    setOfferQr(true)
    // The sheet of an iPhone covers the button. Android goes on trying behind it.
    if (Platform.OS !== 'ios') return
    listening.stop({ message: text(`nfc.${event.kind}`), failed: true })
    setStopped(true)
  })

  useEffect(() => {
    if (!focused || stopped) return
    prepareSignals()
    const listening = listen(text('nfc.prompt'), (event) => onEvent(event, listening))
    return () => listening.stop()
  }, [focused, stopped])

  return (
    <>
      <Paragraph>{hold}</Paragraph>
      <Paragraph quiet>{text(Platform.OS === 'ios' ? 'nfc.where_iphone' : 'nfc.where_android')}</Paragraph>
      {problem !== null && <Problem>{problem}</Problem>}
      {stopped && <Button label={text('nfc.start')} onPress={() => setStopped(false)} />}
      {offerQr && <Button label={text('nfc.use_qr')} onPress={onQr} secondary={stopped} />}
    </>
  )
}

/** The scanner that the screens use: the chip of the tag, or its QR code where the chip does not work. */
export const Scanner: ZoneScanner = (props) => {
  const setting = useNfcSetting()
  const colors = useColors()
  const [qr, setQr] = useState(false)
  if (setting === undefined) return <ActivityIndicator color={colors.action} accessibilityLabel={text('loading')} />
  if (setting === 'none') return <QrScanner {...props} />
  if (qr) {
    return (
      <>
        <QrScanner {...props} />
        <Button label={text('nfc.use_nfc')} onPress={() => setQr(false)} secondary />
      </>
    )
  }
  if (setting === 'off') {
    return (
      <>
        <Problem>{text('nfc.off')}</Problem>
        <Button label={text('nfc.turn_on')} onPress={openNfcSettings} />
        <Button label={text('nfc.use_qr')} onPress={() => setQr(true)} secondary />
      </>
    )
  }
  return <NfcScanner hold={props.hold} onRead={props.onRead} onQr={() => setQr(true)} />
}
