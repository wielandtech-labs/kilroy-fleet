// SPDX-License-Identifier: Apache-2.0
import { createAudioPlayer, setAudioModeAsync, type AudioPlayer } from 'expo-audio'
import { Platform, Vibration } from 'react-native'

/** `good`: the tag was read and is the right one. `bad`: it was not read, or belongs elsewhere. */
export type Signal = 'good' | 'bad'

/**
 * One long vibration, or three short ones, so that they can be told apart through gloves. An iPhone
 * decides the length itself, and takes only the pauses between them.
 */
const vibrations: Record<Signal, number | number[]> = {
  good: 400,
  bad: Platform.OS === 'ios' ? [0, 600, 600] : [0, 150, 120, 150, 120, 150],
}

let players: Record<Signal, AudioPlayer> | null = null

/** Loads the sounds, so that the first one is not late. A phone without sound still vibrates. */
export function prepareSignals(): void {
  if (players !== null) return
  try {
    // Respects the silent switch, and does not stop the driver's music or navigation.
    setAudioModeAsync({ playsInSilentMode: false, interruptionMode: 'mixWithOthers' }).catch(() => {})
    players = {
      good: createAudioPlayer(require('../../assets/sounds/good.wav')),
      bad: createAudioPlayer(require('../../assets/sounds/bad.wav')),
    }
  } catch {
    players = null
  }
}

/** Tells the driver how a scan went, without having to look at the phone. */
export function signal(kind: Signal): void {
  Vibration.vibrate(vibrations[kind])
  prepareSignals()
  const player = players?.[kind]
  player?.seekTo(0).then(() => player.play()).catch(() => {})
}
