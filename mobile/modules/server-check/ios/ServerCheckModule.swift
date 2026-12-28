// SPDX-License-Identifier: Apache-2.0
import ExpoModulesCore

public class ServerCheckModule: Module {
  public func definition() -> ModuleDefinition {
    Name("ServerCheck")

    AsyncFunction("failureOf") { (address: URL) async -> String? in
      await connectionFailure(address)
    }
  }
}
