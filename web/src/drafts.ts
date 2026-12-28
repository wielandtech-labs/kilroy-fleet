// SPDX-License-Identifier: AGPL-3.0-or-later

// Keeps what someone typed in this browser until it is sent, so that closing the page or an
// ended session does not lose it.
import { useEffect } from 'react'
import type { FieldValues, UseFormReturn } from 'react-hook-form'

const prefix = 'kilroy-draft:'

/** Names a draft. It holds the user, because people share tablets. */
export function draftKey(form: string, userId: string, recordId: string): string {
  return `${prefix}${form}:${userId}:${recordId}`
}

export function readDraft<T>(key: string): Partial<T> {
  try {
    return JSON.parse(localStorage.getItem(key) ?? '{}') as Partial<T>
  } catch {
    return {}
  }
}

/** Deletes a draft once it is sent. This also works after the form is gone, when useDraft no longer does. */
export function deleteDraft(key: string) {
  try {
    localStorage.removeItem(key)
  } catch {
    // The browser allows no storage, so there is no draft.
  }
}

/** Keeps the draft up to date while the form is used. `keep` returns what to store, or null for nothing. */
export function useDraft<T extends FieldValues>(form: UseFormReturn<T>, key: string, keep: (values: T) => object | null) {
  const { subscribe } = form
  useEffect(() => subscribe({
    formState: { values: true },
    callback: ({ values }) => {
      const draft = keep(values)
      try {
        if (draft) localStorage.setItem(key, JSON.stringify(draft))
        else localStorage.removeItem(key)
      } catch {
        // The browser allows no storage. The form still works.
      }
    },
  }), [subscribe, key, keep])
}
