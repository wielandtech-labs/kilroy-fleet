// SPDX-License-Identifier: AGPL-3.0-or-later
import Foundation
for host in ["localhost:8443", "expired.badssl.com", "self-signed.badssl.com", "wrong.host.badssl.com", "no-such-host.wielandtech.com", "example.com"] {
  var seen: [String: Int] = [:]
  for _ in 1...12 { seen[await connectionFailure(URL(string: "https://\(host)")!) ?? "nil", default: 0] += 1 }
  print("RESULT \(host): \(seen)")
}
