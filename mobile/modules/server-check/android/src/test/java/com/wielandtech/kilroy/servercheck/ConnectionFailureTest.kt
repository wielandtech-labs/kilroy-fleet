// SPDX-License-Identifier: Apache-2.0
package com.wielandtech.kilroy.servercheck

import java.net.HttpURLConnection
import java.net.ServerSocket
import java.net.URL
import java.net.UnknownHostException
import javax.net.ssl.HttpsURLConnection
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

private const val DAY_MS = 24L * 60 * 60 * 1000

class ConnectionFailureTest {
  private val authority = HeldCertificate.Builder().certificateAuthority(0).build()

  private fun certificate(host: String = "localhost", from: Long = -DAY_MS, until: Long = DAY_MS): HeldCertificate {
    val now = System.currentTimeMillis()
    return HeldCertificate.Builder()
      .signedBy(authority)
      .addSubjectAlternativeName(host)
      .validityInterval(now + from, now + until)
      .build()
  }

  /** Connects to a real TLS server, from a client that trusts the test's authority. */
  private fun failureWith(certificate: HeldCertificate, trusted: Boolean = true): String? {
    val client = HandshakeCertificates.Builder().apply {
      if (trusted) addTrustedCertificate(authority.certificate) else addPlatformTrustedCertificates()
    }.build()
    val server = MockWebServer()
    server.useHttps(HandshakeCertificates.Builder().heldCertificate(certificate).build().sslSocketFactory(), false)
    server.enqueue(MockResponse().setResponseCode(404))
    server.start()
    return server.use {
      connectionFailure(URL("https://localhost:${it.port}/")) { url ->
        (url.openConnection() as HttpsURLConnection).apply { sslSocketFactory = client.sslSocketFactory() }
      }
    }
  }

  @Test
  fun anyAnswerIsNoFailure() = assertNull(failureWith(certificate()))

  @Test
  fun expiredCertificate() =
    assertEquals("certificate_expired", failureWith(certificate(from = -2 * DAY_MS, until = -DAY_MS)))

  @Test
  fun certificateForTheFuture() =
    assertEquals("certificate_invalid", failureWith(certificate(from = DAY_MS, until = 2 * DAY_MS)))

  @Test
  fun certificateFromAnUnknownAuthority() =
    assertEquals("certificate_invalid", failureWith(certificate(), trusted = false))

  @Test
  fun nothingListens() {
    val port = ServerSocket(0).use { it.localPort }
    assertEquals("unreachable", connectionFailure(URL("https://localhost:$port/")))
  }

  @Test
  fun unknownHost() {
    val failure = connectionFailure(URL("https://kilroy.example/")) { url ->
      object : HttpURLConnection(url) {
        override fun connect() = Unit
        override fun disconnect() = Unit
        override fun usingProxy() = false
        override fun getResponseCode(): Int = throw UnknownHostException(url.host)
      }
    }
    assertEquals("not_found", failure)
  }
}
