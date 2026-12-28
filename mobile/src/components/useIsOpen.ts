// SPDX-License-Identifier: Apache-2.0
import { useNavigation } from 'expo-router'

/**
 * Tells whether this is still the screen that the driver sees. Ask before moving to another one
 * after a wait: the driver may have gone back meanwhile, and the router acts on the current screen.
 */
export function useIsOpen(): () => boolean {
  const navigation = useNavigation()
  return () => navigation.isFocused()
}
