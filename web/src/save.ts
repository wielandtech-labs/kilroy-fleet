// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'

interface Options<Input, Output> {
  save: (input: Input) => Promise<Output>
  /** The list that the change makes out of date. It is read again before onSaved. */
  refresh: QueryKey
  /**
   * Called after every save, even if the screen or dialog is gone by then, so only say here that it
   * worked. Close or navigate in mutate(input, { onSuccess }), which is skipped once it is gone.
   */
  onSaved?: (output: Output) => unknown
  /** Forgets the answer as soon as nothing shows it. */
  isSecret?: boolean
}

/** Sends a change to the server and then shows it in the lists. */
export function useSave<Input, Output>({ save, refresh, onSaved, isSecret }: Options<Input, Output>) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: save,
    gcTime: isSecret ? 0 : undefined,
    onSuccess: async (output) => {
      await client.invalidateQueries({ queryKey: refresh })
      await onSaved?.(output)
    },
  })
}
