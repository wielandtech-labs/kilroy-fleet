// SPDX-License-Identifier: Apache-2.0
let serverUrl: string | undefined

/** Sets the address of the fleet's own server, such as `https://kilroy.example.com`. */
export function setServerUrl(url: string) {
  serverUrl = url.replace(/\/+$/, '')
}

/** Used by the generated API client. */
export function getServerUrl(): string {
  if (serverUrl === undefined) throw new Error('The server address is not set')
  return serverUrl
}
