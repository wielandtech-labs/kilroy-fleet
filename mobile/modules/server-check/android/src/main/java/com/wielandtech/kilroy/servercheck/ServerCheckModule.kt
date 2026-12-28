// SPDX-License-Identifier: Apache-2.0
package com.wielandtech.kilroy.servercheck

import expo.modules.kotlin.functions.Coroutine
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import java.net.URL
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

class ServerCheckModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("ServerCheck")

    AsyncFunction("failureOf") Coroutine { address: String ->
      withContext(Dispatchers.IO) { connectionFailure(URL(address)) }
    }
  }
}
