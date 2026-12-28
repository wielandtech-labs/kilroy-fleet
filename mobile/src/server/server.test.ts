// SPDX-License-Identifier: Apache-2.0
import { parseAddress, parseEnrollmentCode } from './address'
import { isOlder } from './version'

test.each([
  ['kilroy.example.com', 'https://kilroy.example.com'],
  ['  HTTPS://Kilroy.Example.com/ ', 'https://kilroy.example.com'],
  ['https://kilroy.example.com:8443/vehicles?page=2', 'https://kilroy.example.com:8443'],
  ['192.168.1.20:8080', 'https://192.168.1.20:8080'],
])('reads the address %j', (typed, url) => {
  expect(parseAddress(typed, false)).toEqual({ url })
})

test.each(['', '   ', 'https://', 'my fleet', 'ftp://kilroy.example.com', 'https://dana:pw@kilroy.example.com', 'dana@example.com'])(
  'refuses %j as an address',
  (typed) => {
    expect(parseAddress(typed, false)).toEqual({ problem: 'bad_address' })
  },
)

test('allows http only in development builds', () => {
  expect(parseAddress('http://192.168.1.20:8080', false)).toEqual({ problem: 'https_required' })
  expect(parseAddress('http://192.168.1.20:8080', true)).toEqual({ url: 'http://192.168.1.20:8080' })
  expect(parseEnrollmentCode('http://kilroy.example.com', false)).toEqual({ problem: 'https_required' })
})

test('an enrollment code holds only an address', () => {
  expect(parseEnrollmentCode('https://kilroy.example.com', false)).toEqual({ url: 'https://kilroy.example.com' })
  for (const code of ['https://kilroy.example.com/t/abc', 'kilroy.example.com', 'WIFI:S:yard;;']) {
    expect(parseEnrollmentCode(code, false)).toEqual({ problem: 'bad_address' })
  }
})

test.each([
  ['1.2.0', '1.2.0', false],
  ['1.2', '1.2.0', false],
  ['1.9.0', '1.10.0', true],
  ['2.0.0', '1.10.0', false],
  ['1.2.0-beta', '1.2.1', true],
  ['1.2.0', 'unknown', false],
])('version %s with minimum %s: older is %s', (version, minimum, older) => {
  expect(isOlder(version, minimum)).toBe(older)
})
