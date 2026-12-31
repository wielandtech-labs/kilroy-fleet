// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../text/index.ts'
import type { Problem, SiteConflictProblem } from './client.gen.ts'

/** An answer other than success. Decide what to do from its code, never from a text. */
export class ApiError extends Error {
  code: string
  status: number // 0 if there was no usable answer
  retryAfter: number // seconds, or 0
  problem?: Partial<Problem> // the whole answer, for errors that carry more than a code

  constructor(code: string, status = 0, retryAfter = 0, problem?: Partial<Problem>) {
    super(code)
    this.name = 'ApiError'
    this.code = code
    this.status = status
    this.retryAfter = retryAfter
    this.problem = problem
  }
}

interface Answer {
  status: number
  data: unknown
  headers: Headers
}
type Success<R extends Answer> = Extract<R, { status: 200 | 201 | 202 | 204 }>['data']

/** Returns the data of a call to the generated client, or throws an ApiError. */
export async function call<R extends Answer>(request: Promise<R>): Promise<Success<R>> {
  let answer: R
  try {
    answer = await request
  } catch {
    // No connection, or something in between answered with a page that is not JSON.
    throw new ApiError('unreachable')
  }
  if (answer.status >= 200 && answer.status < 300) return answer.data as Success<R>
  const problem = await readProblem(answer.data)
  throw new ApiError(problem.code ?? 'other', answer.status, Number(answer.headers.get('Retry-After')) || 0, problem)
}

/** An operation that answers with a file gives its errors as a file too. */
async function readProblem(data: unknown): Promise<Partial<Problem>> {
  const file = data as Partial<Blob> | null
  if (typeof file?.text !== 'function') return (data ?? {}) as Partial<Problem>
  try {
    return JSON.parse(await file.text())
  } catch {
    return {}
  }
}

export function hasCode(error: unknown, code: string): boolean {
  return error instanceof ApiError && error.code === code
}

/** Whether a request may have worked although it failed here, such as when the connection broke. */
export function mayHaveWorked(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 0 || error.status >= 500)
}

/** Says in plain words what went wrong. */
export function errorText(error: unknown): string {
  if (!(error instanceof ApiError)) return t('errors.other')
  switch (error.code) {
    case 'too_many_attempts':
      return t('errors.too_many_attempts', { count: Math.max(1, Math.ceil(error.retryAfter / 60)) })
    case 'site_in_use':
      return t('errors.site_in_use', { count: (error.problem as Partial<SiteConflictProblem>).active_vehicles ?? 0 })
    case 'invalid_credentials':
    case 'invalid_reset_link':
    case 'unauthenticated':
    case 'forbidden':
    case 'not_found':
    case 'unreachable':
    case 'bad_request':
    case 'name_taken':
    case 'unit_number_taken':
    case 'zone_has_tag':
    case 'tag_in_use':
    case 'tag_unusable':
    case 'tag_unassigned':
    case 'vehicle_retired':
    case 'site_retired':
    case 'already_held':
    case 'hold_released':
    case 'email_taken':
    case 'last_admin':
    case 'user_inactive':
    case 'file_too_large':
    case 'draft_exists':
    case 'draft_changed':
    case 'draft_incomplete':
    case 'inspection_type_not_used':
    case 'items_uncovered':
    case 'defect_changed':
    case 'defect_not_pending':
    case 'status_change_not_allowed':
    case 'statement_changed':
    case 'not_a_photo':
    case 'photo_too_large':
    case 'hash_mismatch':
    case 'address_not_allowed':
    case 'address_not_found':
    case 'work_account_required':
    case 'driver_code_taken':
    case 'not_a_driver':
    case 'emergency_admin':
    case 'provider_unreachable':
    case 'removal_not_confirmed':
      return t(`errors.${error.code}`)
    default:
      return t('errors.other')
  }
}
