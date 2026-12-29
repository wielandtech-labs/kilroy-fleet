// SPDX-License-Identifier: Apache-2.0
import { useColorScheme } from 'react-native'

export interface Colors {
  background: string
  text: string
  quiet: string
  border: string
  action: string
  onAction: string
  problem: string
  problemBackground: string
  noticeBackground: string
  success: string
  successBackground: string
  /** Fills a whole page, or the label of a vehicle that must not be operated. */
  danger: string
  onDanger: string
}

/** For reading outdoors, and at night in the cab. Every text color has a contrast of at least 7:1. */
export const palettes: Record<'light' | 'dark', Colors> = {
  light: {
    background: '#ffffff',
    text: '#16202a',
    quiet: '#44515e',
    border: '#7a8794',
    action: '#0b4a78',
    onAction: '#ffffff',
    problem: '#8f1d14',
    problemBackground: '#fdecea',
    noticeBackground: '#e8f0f7',
    success: '#0d4a2b',
    successBackground: '#dcf3e5',
    danger: '#8f1d14',
    onDanger: '#ffffff',
  },
  dark: {
    background: '#10171e',
    text: '#f1f5f8',
    quiet: '#bcc7d1',
    border: '#7f8d9a',
    action: '#9fcdf3',
    onAction: '#0a1a27',
    problem: '#ffbdb5',
    problemBackground: '#3d1411',
    noticeBackground: '#1c2e3d',
    success: '#b4f0cd',
    successBackground: '#10351f',
    danger: '#8f1d14',
    onDanger: '#ffffff',
  },
}

/** Makes something from the colors once for each theme, and gives a hook for the phone's current one. */
export function themed<T>(make: (colors: Colors) => T): () => T {
  const made = { light: make(palettes.light), dark: make(palettes.dark) }
  return function useThemed() {
    return made[useColorScheme() === 'dark' ? 'dark' : 'light']
  }
}

export const useColors = themed((colors) => colors)

/** Large enough to press with gloves on. */
export const touchHeight = 56
