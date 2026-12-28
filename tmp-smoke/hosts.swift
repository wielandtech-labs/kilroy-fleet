// SPDX-License-Identifier: AGPL-3.0-or-later
import Foundation
for host in ["expired.badssl.com", "self-signed.badssl.com", "wrong.host.badssl.com", "no-such-host.wielandtech.com", "example.com"] {
  let failure = await connectionFailure(URL(string: "https://\(host)")!)
  print("RESULT \(host): \(failure ?? "nil")")
}
