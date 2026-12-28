// SPDX-License-Identifier: Apache-2.0

export type Address = { url: string } | { problem: 'bad_address' | 'https_required' }

/**
 * Reads the server address that a person typed. The scheme can be left out, and anything
 * after the host is ignored, so that an address copied from the browser works too.
 */
export function parseAddress(typed: string, allowHttp: boolean = __DEV__): Address {
  const trimmed = typed.trim()
  const scheme = /^([a-z][a-z0-9+.-]*):\/\//i.exec(trimmed)?.[1].toLowerCase()
  if (scheme !== undefined && scheme !== 'https' && scheme !== 'http') return { problem: 'bad_address' }

  let url: URL
  try {
    url = new URL(scheme === undefined ? `https://${trimmed}` : trimmed)
  } catch {
    return { problem: 'bad_address' }
  }
  if (url.hostname === '' || /[\s%]/.test(url.hostname) || url.username !== '' || url.password !== '') {
    return { problem: 'bad_address' }
  }
  if (url.protocol === 'http:' && !allowHttp) return { problem: 'https_required' }
  return { url: `${url.protocol}//${url.host}` }
}

/** Reads an enrollment code, which holds a server address and nothing else. */
export function parseEnrollmentCode(code: string, allowHttp: boolean = __DEV__): Address {
  if (!/^https?:\/\/[^/?#\s]+\/?$/i.test(code.trim())) return { problem: 'bad_address' }
  return parseAddress(code, allowHttp)
}
