// SPDX-License-Identifier: Apache-2.0
// Checks ConnectionFailure.swift on a Mac: swiftc ../ios/ConnectionFailure.swift main.swift -o /tmp/check && /tmp/check
import Foundation
import Security

/// A test authority, and a certificate it signed for kilroy.example.com that expired in March 2025.
let authority = "MIIDJTCCAg2gAwIBAgIUBsiST5/diakb8V5EFJd7Eb94R0QwDQYJKoZIhvcNAQELBQAwGTEXMBUGA1UEAwwOVGVzdCBhdXRob3JpdHkwIBcNMjYxMjI4MDYxMjU1WhgPMjEyNjEyMDQwNjEyNTVaMBkxFzAVBgNVBAMMDlRlc3QgYXV0aG9yaXR5MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAnW1HzBsEhmpG0DAMA3Kl4+wWkrdUXSJM2I3ZEBhF1jaIeJJq4/rzL5Jn3hXHmu+fic9Fm6hygZi7ZYRIk1TWYd60v30M1zciAFKxeDgWB1K2zzWPa23GDuxEPcDofuCPuo21lahPXR5ExYjU9zMRrFa4s2C1xsGRNzCGezBP3vBLRxvR47EHzzwqGlW6xFmmSXw9X23TRpPoC7PjbRYEOo/jE+vmVNCamIEyhBm0bpB+ETt++Nd8dXT1hLsqOa4SQgLR9E6yNVZiV6FLYMJYyJhQWhVYRG9jYswz7rrLgYCfBNY3nOHjLNsOZSf8fbCFkg7aZ5kIVA6x8B3YMA81FwIDAQABo2MwYTAdBgNVHQ4EFgQUSGFYXEXcbLiZq7t4CDl+eKxv6UQwHwYDVR0jBBgwFoAUSGFYXEXcbLiZq7t4CDl+eKxv6UQwDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMCAgQwDQYJKoZIhvcNAQELBQADggEBAH7YrxpY2KcvzQ8n88xxNCQ2eA7n5Gns6sxNebzIOOjerSyQTVWUUrYdcHN6bnOWuUP6EO48VbXOqu4ChPEsGgoPnl8lCBV7kAHEmMBW9h5BgvTavrxxu7NWdJabRNxsAIP60NKn+dftIRAsQmgtI+wK8W39fGYzGhNyItposIpgnjSbk0r6HeKp5ioGxet/0bz7dJvEhMPhAKBLi5QU7LefqFFUwgHHE0YSWZ8hBxmxSO9JiqcqtkMidvYVLlmJUqlFmAaAlHlKoq7Kj93Duw3RYn2936llkSREvfPNp4CPPu4ADPavTvyEmdeRTsMDzjkHCtyQQfIVsBH3W4xhCsU="
let expired = "MIIDMzCCAhugAwIBAgIBATANBgkqhkiG9w0BAQsFADAZMRcwFQYDVQQDDA5UZXN0IGF1dGhvcml0eTAeFw0yNTAxMDEwMDAwMDBaFw0yNTAzMDEwMDAwMDBaMB0xGzAZBgNVBAMMEmtpbHJveS5leGFtcGxlLmNvbTCCASIwDQYJKoZIhvcNAQEBBQADggEPADCCAQoCggEBALXzxFRM3xI3K9oPtdIYbXKSLmruhp7W5GqJKSeC98TIdOp3sxCMs6f5Cv1SddRTGHNkrDzND2rRIeVTFK5T9SgWqQjbcVfJEMhkEIaey/fbTCOla9hvC3DqvF4JXNIHI4yNBR0sCeMnu4aISHq7TPHm1Xg1mqRivCxHtuwC/6obzAhNBJsMDbVnvSXDPNETl3WEWir6gwv1nqouoHRiWYwHs1yxcEIWqJleGbXcenA3RfnOXssGnMrZtvUgMS68rksuNpn7BzvBGgWFmeYOPwRryg6IEXzZK9Cd4jb4rdWhz4QUH1vplNq4ImTMyydWzprJ9D4F7772hwGuoCwsDCMCAwEAAaOBgTB/MB0GA1UdEQQWMBSCEmtpbHJveS5leGFtcGxlLmNvbTATBgNVHSUEDDAKBggrBgEFBQcDATAJBgNVHRMEAjAAMB0GA1UdDgQWBBRKbIr923q7Ac8xmiRpYTYxJ4y9bTAfBgNVHSMEGDAWgBRIYVhcRdxsuJmru3gIOX54rG/pRDANBgkqhkiG9w0BAQsFAAOCAQEAkTQBY0CVEncu3JRzkSBwsF7RXeIG1c/UmEHpF8QkTLsHoKBeeXKeott1oHnr58gN0UT0umLBHNhd1Y2H8KDzQrZeQgLnKdUL4r27Ql9jgIbEOLsedb8r5wt7aK1PosglYLGhhTjGP6ajsdRneZY3EDZxYQDCFxgFgLkqMRhs2ktQCmVd0AtRkS0lLeM76dZTpDbt56Z1DAYiaYCtP0jWeBBQO+EHJGVpZ82qEcoonzkTyUXXYpNpOopZDVfATLri+SwKFapEcXueuw4B2Xgl7/+qPNU+mRuYp60yhQe5IqtqWqQVL7NJb+CGyvrKJ9GPjlJ40yMD5Hema6I4eGgFHQ=="

func certificate(_ base64: String) -> SecCertificate {
  SecCertificateCreateWithData(nil, Data(base64Encoded: base64)! as CFData)!
}

func trust() -> SecTrust {
  var trust: SecTrust?
  SecTrustCreateWithCertificates(certificate(expired), SecPolicyCreateSSL(true, "kilroy.example.com" as CFString), &trust)
  SecTrustSetAnchorCertificates(trust!, [certificate(authority)] as CFArray)
  return trust!
}

/// The authority's own certificate, which no phone trusts.
func untrusted() -> SecTrust {
  var trust: SecTrust?
  SecTrustCreateWithCertificates(certificate(authority), SecPolicyCreateBasicX509(), &trust)
  return trust!
}

func failure(_ code: Int, _ trust: SecTrust? = nil) -> String {
  let userInfo = trust.map { [NSURLErrorFailingURLPeerTrustErrorKey: $0 as Any] } ?? [:]
  return describe(NSError(domain: NSURLErrorDomain, code: code, userInfo: userInfo))
}

let cases: [(String, String, String)] = [
  ("expired, any code", failure(NSURLErrorServerCertificateUntrusted, trust()), "certificate_expired"),
  ("expired, code for TLS", failure(NSURLErrorSecureConnectionFailed, trust()), "certificate_expired"),
  ("untrusted, code for TLS", failure(NSURLErrorSecureConnectionFailed, untrusted()), "certificate_invalid"),
  ("expired, own code", failure(NSURLErrorServerCertificateHasBadDate), "certificate_expired"),
  ("unknown authority", failure(NSURLErrorServerCertificateHasUnknownRoot), "certificate_invalid"),
  ("not valid yet", failure(NSURLErrorServerCertificateNotYetValid), "certificate_invalid"),
  ("unknown host", failure(NSURLErrorCannotFindHost), "not_found"),
  ("no answer", failure(NSURLErrorTimedOut), "unreachable"),
  ("no TLS", failure(NSURLErrorSecureConnectionFailed), "unreachable"),
  ("another kind of error", describe(NSError(domain: "Other", code: 1)), "unreachable"),
]
var failed = false
for (name, got, want) in cases where got != want {
  print("\(name): got \(got), want \(want)")
  failed = true
}
exit(failed ? 1 : 0)
