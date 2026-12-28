// SPDX-License-Identifier: AGPL-3.0-or-later
import Foundation
for host in ["expired.badssl.com", "self-signed.badssl.com", "wrong.host.badssl.com", "no-such-host.wielandtech.com", "example.com"] {
  for _ in 1...4 {
    let failure = await connectionFailure(URL(string: "https://\(host)")!)
    print("RESULT \(host): \(failure ?? "nil")")
  }
}
for host in ["self-signed.badssl.com", "wrong.host.badssl.com"] {
  do { _ = try await URLSession.shared.data(from: URL(string: "https://\(host)")!) } catch {
    let e = error as NSError
    print("RESULT raw \(host) \(e.code) \(e.userInfo.mapValues { String(describing: $0).prefix(160) })")
  }
}
