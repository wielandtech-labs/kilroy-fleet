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
  // The code does not tell certificate problems apart, and can be the one for any failure of TLS.
  if let problem = certificateProblem(error) { return problem }
  switch error.code {
  case NSURLErrorServerCertificateHasBadDate:
    return "certificate_expired"
  case NSURLErrorServerCertificateUntrusted, NSURLErrorServerCertificateHasUnknownRoot,
    NSURLErrorServerCertificateNotYetValid:
    return "certificate_invalid"
  case NSURLErrorCannotFindHost, NSURLErrorDNSLookupFailed:
    return "not_found"
  default:
    return "unreachable"
  }
}

/// Evaluates the certificate that the server sent once more, if there is one.
private func certificateProblem(_ error: NSError) -> String? {
  guard let value = error.userInfo[NSURLErrorFailingURLPeerTrustErrorKey],
    CFGetTypeID(value as CFTypeRef) == SecTrustGetTypeID()
  else { return nil }
  var failure: CFError?
  if SecTrustEvaluateWithError(value as! SecTrust, &failure) { return nil }
  var next = failure.map { $0 as Error as NSError }
  while let current = next {
    if current.domain == NSOSStatusErrorDomain && current.code == Int(errSecCertificateExpired) {
      return "certificate_expired"
    }
    next = current.userInfo[NSUnderlyingErrorKey] as? NSError
  }
  return "certificate_invalid"
}
