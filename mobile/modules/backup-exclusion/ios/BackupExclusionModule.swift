// SPDX-License-Identifier: Apache-2.0
import ExpoModulesCore

public class BackupExclusionModule: Module {
  public func definition() -> ModuleDefinition {
    Name("BackupExclusion")

    Function("excludeFolder") { (path: String) in
      var folder = URL(fileURLWithPath: path, isDirectory: true)
      // Before the first database, so that its files are never in a backup.
      try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
      var values = URLResourceValues()
      values.isExcludedFromBackup = true
      try folder.setResourceValues(values)
    }
  }
}
