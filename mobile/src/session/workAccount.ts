// SPDX-License-Identifier: Apache-2.0

// A sign-in with a work account happens in the phone's browser, which then opens the app again.
import * as Crypto from 'expo-crypto'
import { openAuthSessionAsync } from 'expo-web-browser'

/** The server sends the browser here. The scheme is in app.json. */
const returnAddress = 'kilroy-fleet://work-account'

/** Why the server did not sign anyone in. */
export class WorkAccountError extends Error {
  constructor(readonly problem: string) {
    super(`The sign-in with a work account failed: ${problem}`)
  }
}

/** A secret of this app. The server gets only its hash now, and later the secret, together with the code. */
export async function newVerifier(): Promise<{ verifier: string; challenge: string }> {
  const verifier = Array.from(Crypto.getRandomBytes(32), (byte) => byte.toString(16).padStart(2, '0')).join('')
  const hash = await Crypto.digestStringAsync(Crypto.CryptoDigestAlgorithm.SHA256, verifier, { encoding: Crypto.CryptoEncoding.BASE64 })
  return { verifier, challenge: hash.replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '') }
}

export interface BrowserAnswer {
  code?: string
  problem?: string
}

let listener: ((answer: BrowserAnswer) => void) | null = null
let early: BrowserAnswer | null = null
/** Android gives the same address twice. */
let last: string | null = null

/** Takes an address that opened the app. Returns whether the browser sent it after a sign-in. */
export function receive(address: string): boolean {
  if (address !== returnAddress && !address.startsWith(`${returnAddress}?`)) return false
  if (address === last) return true
  last = address
  const values = new URLSearchParams(address.split('?')[1] ?? '')
  const answer = { code: values.get('code') ?? undefined, problem: values.get('problem') ?? undefined }
  if (listener === null) early = answer
  else listener(answer)
  return true
}

/** Hands over every answer until the returned function is called, also one that came while the app was starting. */
export function listen(handle: (answer: BrowserAnswer) => void): () => void {
  listener = handle
  if (early !== null) handle(early)
  early = null
  return () => {
    if (listener === handle) listener = null
  }
}

/** Opens the browser. The answer comes to `listen`: an iPhone gives it here, and Android opens the app with it. */
export async function openBrowser(address: string): Promise<void> {
  last = null
  const result = await openAuthSessionAsync(address, returnAddress)
  if (result.type === 'success') receive(result.url)
}
