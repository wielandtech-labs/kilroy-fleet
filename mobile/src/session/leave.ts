// SPDX-License-Identifier: Apache-2.0
import { Alert } from 'react-native'
import { countedText, text } from '../text'

/** Runs `leave` right away if everything is sent. Otherwise warns the driver and lets them choose. */
function warnIfUnsent(unsent: number, message: string, confirm: string, leave: () => void): void {
  if (unsent === 0) return leave()
  Alert.alert(text('leave.title'), message, [
    { text: text('cancel'), style: 'cancel' },
    { text: confirm, style: 'destructive', onPress: leave },
  ])
}

export function confirmSignOut(unsent: number, leave: () => void): void {
  warnIfUnsent(unsent, countedText('leave.sign_out', unsent), text('leave.sign_out_anyway'), leave)
}

export function confirmOtherServer(unsent: number, organization: string, leave: () => void): void {
  warnIfUnsent(unsent, countedText('leave.other_server', unsent, { organization }), text('leave.other_server_anyway'), leave)
}
