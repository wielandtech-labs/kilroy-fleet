// SPDX-License-Identifier: Apache-2.0
import ExpoModulesCore

public class BackupExclusionModule: Module {
  public func definition() -> ModuleDefinition {
    Name("BackupExclusion")

    Function("excludeFolder") { (url: URL) in
      var folder = url
      // Before the first file, so that no file is ever in a backup.
      try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
      var values = URLResourceValues()
      values.isExcludedFromBackup = true
      try folder.setResourceValues(values)
    }
  }
}
