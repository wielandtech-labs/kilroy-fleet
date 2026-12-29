// SPDX-License-Identifier: Apache-2.0
import { File, Paths } from 'expo-file-system'
import { shareAsync } from 'expo-sharing'
import { Platform } from 'react-native'
import { appVersion, type State } from '../session/session'
import { text } from '../text'
import type { OutboxItem } from './outbox'

/**
 * What an admin needs to find out why an inspection or a review was refused. It never holds a token, and leaves
 * out what the phone read from tags, because that is enough to print a copy of them.
 */
export function diagnosticOf(item: OutboxItem, { server, account, connection }: State): object {
  return {
    app_version: appVersion,
    platform: `${Platform.OS} ${Platform.Version}`,
    server: server?.url,
    connection,
    signed_in_as: account?.user.id,
    created_at: new Date().toISOString(),
    unit_number: item.unitNumber,
    kind: item.kind,
    inspection_type: item.type,
    record_sent_at: item.sentAt,
    refusal: item.refusal,
    photos: item.photos,
    record:
      item.kind === 'review'
        ? item.record
        : { ...item.record, scans: item.record.scans.map(({ raw, ...scan }) => ({ ...scan, raw_length: raw?.length })) },
  }
}

/** Writes the file and opens the phone's own window for sharing. */
export async function shareDiagnostic(item: OutboxItem, state: State): Promise<void> {
  const file = new File(Paths.cache, `kilroy-${item.kind}-${item.id}.json`)
  await file.write(JSON.stringify(diagnosticOf(item, state), null, 2))
  await shareAsync(file.uri, { mimeType: 'application/json', UTI: 'public.json', dialogTitle: text('sending.share') })
}
