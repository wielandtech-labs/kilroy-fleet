// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery } from '@tanstack/react-query'
import { EventType, listWebhooks } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import { limit, readAll } from '../../lists.ts'
import { t } from '../../text/index.ts'

export const webhooksKey = ['webhooks']

export function useWebhooks() {
  return useQuery({ queryKey: webhooksKey, queryFn: () => readAll((cursor) => call(listWebhooks({ limit, cursor }))) })
}

export function eventName(type: EventType): string {
  return t(`event_type.${type}`)
}

/** Names events in the order of the form, whatever the order of the server. */
export function eventNames(types: EventType[]): string {
  return Object.values(EventType).filter((type) => types.includes(type)).map(eventName).join(', ')
}
