// SPDX-License-Identifier: AGPL-3.0-or-later
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { Link, NavLink, Outlet, ScrollRestoration, useLocation, useNavigate } from 'react-router'
import { signOut, type User } from '../api/client.gen.ts'
import { call, errorText, hasCode } from '../api/errors.ts'
import { useNotify } from '../components/Notifications.tsx'
import SignIn from '../pages/SignIn.tsx'
import UseTheApp from '../pages/UseTheApp.tsx'
import type { Screen } from '../screens.tsx'
import { canOpen, setUser, useOrgName, useSession } from '../session.ts'
import { t } from '../text/index.ts'
import { useWorkAccountProblem } from '../workAccount.ts'
import Plain from './Plain.tsx'

/**
 * The frame around every screen. Someone who is not signed in gets the sign-in page at the
 * same address, so that afterwards they are where they wanted to go.
 */
export default function Shell({ screens }: { screens: Screen[] }) {
  const session = useSession()
  if (session.data) return <SignedIn key={session.data.id} user={session.data} screens={screens} />
  if (session.data === null) return <SignIn />
  if (session.isPending) return <main className="plain"><output>{t('loading')}</output></main>
  return (
    <Plain title={t('crash.title')}>
      <p role="alert">{errorText(session.error)}</p>
      <button type="button" onClick={() => void session.refetch()}>{t('try_again')}</button>
    </Plain>
  )
}

function SignedIn({ user, screens }: { user: User; screens: Screen[] }) {
  const orgName = useOrgName()
  const main = useRef<HTMLElement>(null)
  const { pathname } = useLocation()
  const notify = useNotify()
  const problem = useWorkAccountProblem() // confirming a certification can fail too
  useEffect(() => { if (problem) notify({ tone: 'error', text: problem }) }, [problem, notify])
  const [menuOpen, setMenuOpen] = useState(false)

  // A new screen does not load a new page, so move the keyboard and screen readers to it.
  const shown = useRef(pathname)
  useEffect(() => {
    if (shown.current === pathname) return
    shown.current = pathname
    setMenuOpen(false)
    main.current?.focus({ preventScroll: true })
  }, [pathname])

  const open = screens.filter((screen) => canOpen(user, screen))
  const menu = open.filter((screen) => screen.menu)
  return (
    <div className="shell">
      <a className="skip" href="#main" onClick={(event) => { event.preventDefault(); main.current?.focus() }}>
        {t('shell.skip')}
      </a>
      <header>
        <Link className="org" to="/">{orgName || t('product')}</Link>
        <span className="user">{user.name}</span>
        <SignOutButton />
        {menu.length > 0 && (
          <button type="button" className="menu-button" aria-expanded={menuOpen} aria-controls="menu" onClick={() => setMenuOpen(!menuOpen)}>
            {t('shell.menu')}
          </button>
        )}
      </header>
      {menu.length > 0 && (
        <nav id="menu" aria-label={t('shell.main_menu')} className={menuOpen ? 'open' : undefined}>
          <ul>
            {menu.map((screen) => (
              <li key={screen.path}><NavLink to={screen.path}>{screen.menu}</NavLink></li>
            ))}
          </ul>
        </nav>
      )}
      <main id="main" ref={main} tabIndex={-1}>
        {open.length === 0 ? <UseTheApp /> : <Outlet />}
      </main>
      <ScrollRestoration />
    </div>
  )
}

const signingOut = 'signing-out'

function SignOutButton() {
  const client = useQueryClient()
  const navigate = useNavigate()
  const { state } = useLocation()
  const notify = useNotify()
  const leave = useMutation({
    mutationFn: () => call(signOut()),
    onSuccess: () => setUser(client, null),
    onError: (error) => {
      if (!hasCode(error, 'unauthenticated')) notify({ tone: 'error', text: errorText(error) })
    },
  })
  // First go home, because the next person should not start where this one stopped. A screen
  // with unsaved changes can stop that, and then nobody is signed out.
  const { mutate } = leave
  const isLeaving = state === signingOut
  useEffect(() => {
    if (!isLeaving) return
    void navigate('/', { replace: true }) // so that going back or reloading does not sign out again
    mutate()
  }, [isLeaving, navigate, mutate])
  return (
    <button type="button" aria-disabled={leave.isPending} onClick={() => { if (!leave.isPending) void navigate('/', { state: signingOut }) }}>
      {t('shell.sign_out')}
    </button>
  )
}

