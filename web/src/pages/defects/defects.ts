// SPDX-License-Identifier: AGPL-3.0-or-later

// What the queue and the page of a defect have in common.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { DefectStatus, type Defect, type DefectDetail, type User } from '../../api/client.gen.ts'
import { call, errorText, hasCode } from '../../api/errors.ts'
import { useNotify } from '../../components/Notifications.tsx'
import { usePeople, vehiclesKey } from '../../lists.ts'
import { hasRole, useSession } from '../../session.ts'
import { t } from '../../text/index.ts'

export const defectsKey = ['defects']
export const listKey = [...defectsKey, 'list']
export const defectKey = (id?: string) => [...defectsKey, 'one', id]

export type Tab = 'pending' | 'fixed'

/** The statuses of the defects that still have to be dealt with, and of the others. */
export const statusesIn: Record<Tab, DefectStatus[]> = {
  pending: [DefectStatus.open, DefectStatus.in_progress, DefectStatus.waiting_parts],
  fixed: [DefectStatus.resolved, DefectStatus.closed],
}

export function isPending({ status }: Defect): boolean {
  return statusesIn.pending.includes(status)
}

/** Names a defect by its vehicle and component, which not every defect has. */
export function defectName({ component_name: component, zone_name: zone }: Defect, unit = ''): string {
  return component ? t('defects.name_zone', { unit, component, zone }) : unit
}

/** Whether the user can work on defects. Someone who can only certify cannot. */
export function isShop(user: User): boolean {
  return hasRole(user, ['mechanic', 'manager'])
}

/**
 * Returns a function that names a user. Someone who can only certify repairs may not read
 * the names, and sees just their own.
 */
export function useNames() {
  const { data: user } = useSession()
  const people = usePeople(!!user && isShop(user))
  const nameOf = (id?: string) => (id === user?.id ? user?.name : people.data?.find((person) => person.id === id)?.name) ?? t('defect.another_user')
  return { nameOf, query: people, isReady: !people.isLoading && !people.isLoadingError }
}

type Answer = Parameters<typeof call>[0]

/** Changes a defect, and shows the defect that the server returns. If someone was faster, it shows the latest one. */
export function useChange<Input>(id: string, change: (input: Input) => Answer, onSaved?: (input: Input) => void) {
  const client = useQueryClient()
  const notify = useNotify()
  return useMutation({
    mutationFn: async (input: Input) => (await call(change(input))) as DefectDetail,
    onSuccess: (detail, input) => {
      showDefect(client, detail)
      onSaved?.(input)
    },
    onError: async (error) => {
      // The form that failed goes away with the defect's status, so say it elsewhere.
      if (hasCode(error, 'defect_not_pending')) notify({ tone: 'error', text: errorText(error) })
      if (!isOutdated(error)) return
      void client.invalidateQueries({ queryKey: vehiclesKey })
      await client.invalidateQueries({ queryKey: defectKey(id) })
    },
  })
}

/** Whether the server refused a change because the defect is not what the screen shows. */
export function isOutdated(error: unknown): boolean {
  return ['defect_changed', 'defect_not_pending', 'status_change_not_allowed'].some((code) => hasCode(error, code))
}

export function showDefect(client: ReturnType<typeof useQueryClient>, detail: DefectDetail) {
  const queryKey = defectKey(detail.defect.id)
  void client.cancelQueries({ queryKey }) // an answer on its way is out of date
  client.setQueryData(queryKey, detail)
  void client.invalidateQueries({ queryKey: listKey })
  void client.invalidateQueries({ queryKey: vehiclesKey }) // a defect can change the status of its vehicle
}
