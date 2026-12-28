// SPDX-License-Identifier: Apache-2.0
package com.wielandtech.kilroy.servercheck

import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.net.UnknownHostException
import java.security.cert.CertPathValidatorException
import java.security.cert.CertificateException
import java.security.cert.CertificateExpiredException
import javax.net.ssl.SSLPeerUnverifiedException

private const val TIMEOUT_MS = 10_000

/** Connects to [url] and says why that failed, or returns null if any answer came back. */
internal fun connectionFailure(
  url: URL,
  open: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
): String? {
  val connection = open(url)
  connection.connectTimeout = TIMEOUT_MS
  connection.readTimeout = TIMEOUT_MS
  connection.instanceFollowRedirects = false
  return try {
    connection.responseCode
    null
  } catch (error: IOException) {
    describe(error)
  } finally {
    connection.disconnect()
  }
}

/** Android wraps the reason in several layers of exceptions, which differ between versions. */
private fun describe(error: Throwable): String {
  val causes = generateSequence(error) { it.cause }.take(20).toList()
  return when {
    causes.any(::isExpired) -> "certificate_expired"
    causes.any { it is CertificateException || it is CertPathValidatorException || it is SSLPeerUnverifiedException } ->
      "certificate_invalid"
    causes.any { it is UnknownHostException } -> "not_found"
    else -> "unreachable"
  }
}

private fun isExpired(error: Throwable): Boolean =
  error is CertificateExpiredException ||
    (error is CertPathValidatorException && error.reason == CertPathValidatorException.BasicReason.EXPIRED)
