// SPDX-License-Identifier: Apache-2.0
import type { Problem } from '../../api/client.gen'

/** The server refused a request. `code` is the stable name that the API gives the reason. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string | undefined,
    readonly retryAfterSeconds: number | undefined,
    /** What went wrong, for an admin. It is not translated, so do not show it to the driver. */
    readonly detail?: string,
  ) {
    super(`The server answered ${status} ${code ?? ''}`.trimEnd())
  }
}

/** No usable answer arrived. The server may still have received the request. */
export class NoAnswerError extends Error {}

const timeoutMs = 15_000

/** Options for every request. Call `done` after reading the answer, to stop the timer. */
export function requestOptions(token?: string, timeout = timeoutMs): { options: RequestInit; done: () => void } {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)
  const options: RequestInit = {
    signal: controller.signal,
    // Tokens travel in a header, and must not follow a redirect to another server.
    credentials: 'omit',
    redirect: 'manual',
    headers: token === undefined ? {} : { Authorization: `Bearer ${token}` },
  }
  return { options, done: () => clearTimeout(timer) }
}

export interface Reply {
  status: number
  data: unknown
  headers: Headers
}
export type Success<R extends Reply> = Extract<R, { status: 200 | 201 | 204 }>['data']

export interface SendOptions {
  token?: string
  timeout?: number
}

/** Calls the generated client. Returns the data of a success, and throws for everything else. */
export async function send<R extends Reply>(
  request: (options: RequestInit) => Promise<R>,
  { token, timeout }: SendOptions = {},
): Promise<Success<R>> {
  const { options, done } = requestOptions(token, timeout)
  let reply: R
  try {
    reply = await request(options)
  } catch (cause) {
    throw new NoAnswerError('The server gave no usable answer', { cause })
  } finally {
    done()
  }
  if (reply.status >= 200 && reply.status < 300) return reply.data as Success<R>
  const problem = reply.data as Partial<Problem> | null
  const retryAfter = Number.parseInt(reply.headers.get('Retry-After') ?? '', 10)
  throw new ApiError(reply.status, problem?.code, Number.isNaN(retryAfter) ? undefined : retryAfter, problem?.detail)
}
