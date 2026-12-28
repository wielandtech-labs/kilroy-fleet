// SPDX-License-Identifier: Apache-2.0
import Foundation
import Security

/// Connects to `url` and says why that failed, or returns nil if any answer came back.
func connectionFailure(_ url: URL) async -> String? {
  for _ in 1...4 {
    let certificate = CertificateCheck()
    guard let error = await connect(to: url, certificate) else { return nil }
    if let problem = certificate.problem { return problem }
    // A server that hangs up early hides the state of its certificate, so ask it again.
    if error.code != NSURLErrorSecureConnectionFailed { return describe(error) }
  }
  return "unreachable"
}

private func connect(to url: URL, _ certificate: CertificateCheck) async -> NSError? {
  let configuration = URLSessionConfiguration.ephemeral
  configuration.timeoutIntervalForRequest = 10
  let session = URLSession(configuration: configuration, delegate: certificate, delegateQueue: nil)
  defer { session.invalidateAndCancel() }
  do {
    _ = try await session.data(from: url)
    return nil
  } catch {
    return error as NSError
  }
}

/// Looks at the certificate as it arrives. The error that follows does not always include it:
/// if the server closes the connection first, iOS reports only that.
private final class CertificateCheck: NSObject, URLSessionDelegate, @unchecked Sendable {
  private let lock = NSLock()
  private var found: String?

  var problem: String? {
    lock.withLock { found }
  }

  func urlSession(
    _ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
  ) {
    if let trust = challenge.protectionSpace.serverTrust {
      let problem = certificateProblem(trust)
      lock.withLock { found = problem }
    }
    completionHandler(.performDefaultHandling, nil)
  }
}

func describe(_ error: NSError) -> String {
  guard error.domain == NSURLErrorDomain else { return "unreachable" }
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

func certificateProblem(_ trust: SecTrust) -> String? {
  var failure: CFError?
  if SecTrustEvaluateWithError(trust, &failure) { return nil }
  var next = failure.map { $0 as Error as NSError }
  while let current = next {
    if current.domain == NSOSStatusErrorDomain && current.code == Int(errSecCertificateExpired) {
      return "certificate_expired"
    }
    next = current.userInfo[NSUnderlyingErrorKey] as? NSError
  }
  return "certificate_invalid"
}
