// SPDX-License-Identifier: Apache-2.0
import type { ComponentType } from 'react'
import { useRef } from 'react'
import { QrCamera } from '../components/QrCamera'
import type { TagReading } from './walkaround'

export interface ZoneScannerProps {
  /** What the driver can do instead, if the phone does not let the app scan. */
  why: string
  /** Called once. To read another tag, show the scanner again. */
  onRead: (reading: TagReading) => void
}

/**
 * A way to read the tag of a zone. It only says what it read, and not whether the tag is the right
 * one, so that the screens work the same for each kind of tag.
 */
export type ZoneScanner = ComponentType<ZoneScannerProps>

/** Reads the QR code that is printed on a tag. */
const QrScanner: ZoneScanner = ({ why, onRead }) => {
  const done = useRef(false)
  const onCode = (raw: string) => {
    if (done.current) return
    done.current = true
    onRead({ method: 'qr', raw, phoneTime: new Date() })
  }
  return <QrCamera why={why} onCode={onCode} />
}

/** The scanner that the screens use. */
export const Scanner: ZoneScanner = QrScanner
