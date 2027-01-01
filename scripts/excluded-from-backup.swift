// SPDX-License-Identifier: AGPL-3.0-or-later
// Prints whether iOS leaves a folder out of backups. check-ios-backup.sh runs it inside a simulated iPhone.
import Foundation

let folder = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
let values = try folder.resourceValues(forKeys: [.isExcludedFromBackupKey])
print(values.isExcludedFromBackup == true ? "excluded" : "included")
