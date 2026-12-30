// SPDX-License-Identifier: Apache-2.0
import { act, fireEvent, screen } from '@testing-library/react-native'
import { renderRouter } from 'expo-router/testing-library'
import { Vibration } from 'react-native'
import { FleetDatabase } from '../fleet/database'
import { loadInspection } from '../walkaround/walkaround'
import { kilroyUrl } from './server'

export const button = (name: string | RegExp) => screen.findByRole('button', { name })
export const press = async (name: string | RegExp) => fireEvent.press(await button(name))
export const type = async (label: string, value: string) => fireEvent.changeText(await screen.findByLabelText(label), value)

/** Moves the clock, which the router's tests stop. */
export const wait = (ms = 20) => act(async () => void (await jest.advanceTimersByTimeAsync(ms)))

export async function signIn() {
  await renderRouter('./src/app', { initialUrl: '/' })
  await type('Server address', 'kilroy.example.com')
  await press('Connect')
  await press('Yes, connect')
  await type('Email address', 'dana@example.com')
  await type('Password', 'correct horse')
  await press('Sign in')
  await button('Start an inspection')
}

/** Opens the zone at the front of T-1, which nobody has scanned yet. */
export async function openFront() {
  await signIn()
  await press('Start an inspection')
  await press('T-1, No open defects')
  await press('Start Pre-trip')
  await press('Start the inspection')
  await press('Front, Not done')
}

/** Every scan on the phone, also one that would only start an inspection. */
export async function savedScans() {
  const database = await FleetDatabase.open(kilroyUrl)
  const inspections = await database.db.getAllAsync<{ id: string; user_id: string }>('SELECT id, user_id FROM inspections')
  const loaded = await Promise.all(inspections.map(({ id, user_id }) => loadInspection(database, user_id, id)))
  const starting = await database.db.getAllAsync<{ method: string; raw: string }>('SELECT method, raw FROM starting_scans')
  return [...loaded.flatMap((inspection) => inspection!.scans), ...starting]
}

/** Lists the vibrations from now on: a long one for a good scan, several for a bad one. */
export function feelSignals(): string[] {
  const felt: string[] = []
  jest.spyOn(Vibration, 'vibrate').mockImplementation((pattern) => void felt.push(Array.isArray(pattern) ? 'bad' : 'good'))
  return felt
}
