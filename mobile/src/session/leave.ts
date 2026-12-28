// SPDX-License-Identifier: Apache-2.0
import { Alert } from 'react-native'
import { countedText, text } from '../text'
import { unsentWork } from './unsent'

/** Runs `leave` right away if everything is sent. Otherwise warns the driver and lets them choose. */
async function warnIfUnsent(message: (count: number) => string, confirm: string, leave: () => void): Promise<void> {
  const count = await unsentWork.count()
  if (count === 0) {
    leave()
    return
  }
  Alert.alert(text('leave.title'), message(count), [
    { text: text('cancel'), style: 'cancel' },
    { text: confirm, style: 'destructive', onPress: leave },
  ])
}

export function confirmSignOut(leave: () => void): Promise<void> {
  return warnIfUnsent((count) => countedText('leave.sign_out', count), text('leave.sign_out_anyway'), leave)
}

export function confirmOtherServer(organization: string, leave: () => void): Promise<void> {
  return warnIfUnsent(
    (count) => countedText('leave.other_server', count, { organization }),
    text('leave.other_server_anyway'),
    leave,
  )
}
