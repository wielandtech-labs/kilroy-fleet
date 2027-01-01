// SPDX-License-Identifier: Apache-2.0
import '../test/android'
import { excludeFolder } from '../../modules/backup-exclusion'
import { keepOutOfBackups } from './backups'

test('does not look for the iPhone code on Android, where backups are off', () => {
  keepOutOfBackups()
  expect(excludeFolder).not.toHaveBeenCalled()
})
