// SPDX-License-Identifier: Apache-2.0
import Foundation
import Security

/// Connects to `url` and says why that failed, or returns nil if any answer came back.
func connectionFailure(_ url: URL) async -> String? {
  let configuration = URLSessionConfiguration.ephemeral
  configuration.timeoutIntervalForRequest = 10
  let session = URLSession(configuration: configuration)
  defer { session.invalidateAndCancel() }
  do {
    _ = try await session.data(from: url)
    return nil
  } catch {
    return describe(error as NSError)
  }
}

func describe(_ error: NSError) -> String {
  guard error.domain == NSURLErrorDomain else { return "unreachable" }
  switch error.code {
  case NSURLErrorServerCertificateHasBadDate, NSURLErrorServerCertificateUntrusted,
    NSURLErrorServerCertificateHasUnknownRoot, NSURLErrorServerCertificateNotYetValid,
    NSURLErrorSecureConnectionFailed:
    if isExpired(error) { return "certificate_expired" }
    return error.code == NSURLErrorSecureConnectionFailed ? "unreachable" : "certificate_invalid"
  case NSURLErrorCannotFindHost, NSURLErrorDNSLookupFailed:
    return "not_found"
  default:
    return "unreachable"
  }
}

/// iOS reports most certificate problems with the same code, so this evaluates the certificate again.
private func isExpired(_ error: NSError) -> Bool {
  guard let value = error.userInfo[NSURLErrorFailingURLPeerTrustErrorKey],
    CFGetTypeID(value as CFTypeRef) == SecTrustGetTypeID()
  else {
    return error.code == NSURLErrorServerCertificateHasBadDate
  }
  var failure: CFError?
  if SecTrustEvaluateWithError(value as! SecTrust, &failure) { return false }
  var next = failure.map { $0 as Error as NSError }
  while let current = next {
    if current.domain == NSOSStatusErrorDomain && current.code == Int(errSecCertificateExpired) { return true }
    next = current.userInfo[NSUnderlyingErrorKey] as? NSError
  }
  return false
}
