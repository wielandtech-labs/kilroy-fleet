// SPDX-License-Identifier: AGPL-3.0-or-later

// Signing in with a work account leaves the dashboard: the browser goes to the server, on to
// the provider, and comes back to the page where it started. If that failed, the address says why.
import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { getStartWorkAccountSignInUrl } from './api/client.gen.ts'
import { t } from './text/index.ts'

/** Where to send the browser. With `confirm`, the provider asks again who is there. */
export function workAccountUrl(returnTo: string, confirm = false): string {
  return getStartWorkAccountSignInUrl({ return_to: returnTo, ...(confirm && { confirm }) })
}

/** Says why the last sign-in with a work account failed, and takes the reason out of the address. */
export function useWorkAccountProblem(): string | undefined {
  const { pathname, search, hash } = useLocation()
  const navigate = useNavigate()
  const [problem] = useState(() => new URLSearchParams(search).get('problem'))
  useEffect(() => {
    const params = new URLSearchParams(search)
    if (!params.has('problem')) return
    params.delete('problem')
    void navigate({ pathname, search: params.toString(), hash }, { replace: true })
  }, [pathname, search, hash, navigate])
  return problem === null ? undefined : problemText(problem)
}

function problemText(problem: string): string {
  switch (problem) {
    case 'not_available':
    case 'provider_unreachable':
    case 'cancelled':
    case 'expired':
    case 'email_not_verified':
    case 'no_account':
    case 'not_confirmed':
    case 'too_many_attempts':
      return t(`work_account.${problem}`)
    default:
      return t('work_account.failed')
  }
}
