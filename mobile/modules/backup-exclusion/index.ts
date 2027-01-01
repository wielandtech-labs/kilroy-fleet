// SPDX-License-Identifier: Apache-2.0
import { requireNativeModule } from 'expo'

interface BackupExclusion {
  excludeFolder(path: string): void
}

/**
 * Keeps a folder and everything in it out of iCloud and computer backups. Creates the folder if it is
 * missing, and leaves its files as they are. Only for iPhones: on Android, app.json turns backups off.
 */
export function excludeFolder(path: string): void {
  requireNativeModule<BackupExclusion>('BackupExclusion').excludeFolder(path)
}
