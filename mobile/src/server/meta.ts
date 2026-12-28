// SPDX-License-Identifier: Apache-2.0
import { getGetMetaUrl, type Meta } from '../../api/client.gen'
import { setServerUrl } from '../../api/server'
import { failureOf } from '../../modules/server-check'
import type { text } from '../text'
import { requestOptions } from './send'

type ProblemKey = Extract<Parameters<typeof text>[0], `connect_problem.${string}`>
export type ServerProblem = ProblemKey extends `connect_problem.${infer Name}` ? Name : never

export type MetaResult = { meta: Meta } | { problem: ServerProblem }

/**
 * Asks a server to describe itself, and makes it the one that the API client talks to.
 * With `diagnose`, a failed connection takes longer, to find out why it failed.
 * It does not use the client's own `getMeta`, which hides the status of an answer that is not JSON.
 */
export async function readMeta(url: string, { diagnose }: { diagnose: boolean }): Promise<MetaResult> {
  setServerUrl(url)
  const { options, done } = requestOptions()
  let status: number
  let body: string
  try {
    const response = await fetch(getGetMetaUrl(), options)
    status = response.status
    body = await response.text()
  } catch {
    if (!diagnose) return { problem: 'unreachable' }
    // `fetch` does not say why it failed in a way that is the same on every phone.
    return { problem: (await failureOf(url).catch(() => null)) ?? 'unreachable' }
  } finally {
    done()
  }
  if (status >= 500) return { problem: 'server_error' }
  const meta = status === 200 ? parseMeta(body) : undefined
  return meta === undefined ? { problem: 'not_kilroy' } : { meta }
}

function parseMeta(body: string): Meta | undefined {
  let value: Partial<Meta> | null
  try {
    value = JSON.parse(body)
  } catch {
    return undefined
  }
  const isMeta =
    typeof value?.server_version === 'string' &&
    typeof value.minimum_app_version === 'string' &&
    typeof value.organization_name === 'string'
  return isMeta ? (value as Meta) : undefined
}
