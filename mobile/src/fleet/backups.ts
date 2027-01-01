// SPDX-License-Identifier: Apache-2.0
import { defaultDatabaseDirectory } from 'expo-sqlite'
import { Platform } from 'react-native'
import { excludeFolder } from '../../modules/backup-exclusion'
import { photoFolder } from '../photos/photos'

const folders = [
  // The databases of all servers, and the files that SQLite puts beside them.
  () => defaultDatabaseDirectory,
  // Without its database, nothing would ever send or delete a photo from a backup.
  () => photoFolder().uri,
]

/**
 * Keeps the work on this phone out of iPhone backups. Runs at every start, because earlier versions of the
 * app did not do this.
 */
export function keepOutOfBackups(): void {
  if (Platform.OS !== 'ios') return
  for (const folder of folders) {
    try {
      excludeFolder(folder())
    } catch {
      // Drivers can still work, and the next start tries again.
    }
  }
}
