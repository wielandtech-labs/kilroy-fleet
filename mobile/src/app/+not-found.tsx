// SPDX-License-Identifier: Apache-2.0
import { Redirect } from 'expo-router'

/** A link that no screen matches opens the app as usual. */
export default function NotFound() {
  return <Redirect href="/" />
}
