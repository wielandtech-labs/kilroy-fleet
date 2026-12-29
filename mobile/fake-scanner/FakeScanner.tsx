// SPDX-License-Identifier: Apache-2.0
import { Field, Paragraph } from '../src/components/ui'
import type { ZoneScanner } from '../src/walkaround/scanner'

/** `scripts/check-fake-scanner.sh` looks for this text in the built apps, so it must not be anywhere else. */
const marker = 'Fake scanner for tests'

/**
 * Takes the text of a tag from the keyboard, because an emulator has neither a tag nor a QR code in front
 * of it. metro.config.js puts it in the place of the real scanner, only in the app for the end-to-end test.
 */
export const Scanner: ZoneScanner = ({ aim, onRead }) => (
  <>
    <Paragraph>{aim}</Paragraph>
    <Field
      label={marker}
      autoCapitalize="none"
      autoCorrect={false}
      onSubmitEditing={({ nativeEvent }) => onRead({ method: 'qr', raw: nativeEvent.text, phoneTime: new Date() })}
    />
  </>
)
