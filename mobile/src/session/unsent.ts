// SPDX-License-Identifier: Apache-2.0

/**
 * Work on this phone that the server does not have yet. Nothing creates any so far;
 * the queue of unsent inspections will answer here.
 */
export const unsentWork = {
  count: async (): Promise<number> => 0,
}
