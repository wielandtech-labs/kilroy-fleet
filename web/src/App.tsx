// SPDX-License-Identifier: AGPL-3.0-or-later
import { QueryClientProvider } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { createBrowserRouter, type RouteObject } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { NotificationsProvider } from './components/Notifications.tsx'
import { watchForCrashes } from './crashes.ts'
import Crash from './pages/Crash.tsx'
import { NoAccess, NotFound } from './pages/NotFound.tsx'
import ResetPassword from './pages/ResetPassword.tsx'
import { screens as allScreens, type Screen } from './screens.tsx'
import { newQueryClient } from './session.ts'
import RoleGate from './shell/RoleGate.tsx'
import Shell from './shell/Shell.tsx'

function routes(screens: Screen[]): RouteObject[] {
  return [
    {
      errorElement: <main className="plain"><Crash /></main>,
      children: [
        { path: '/reset-password', element: <ResetPassword /> },
        {
          element: <Shell screens={screens} />,
          children: [
            {
              // A screen that fails leaves the header and the menu in place.
              errorElement: <Crash />,
              children: [
                ...screens.map(({ path, roles, permission, element }) => ({
                  path,
                  element: <RoleGate roles={roles} permission={permission} otherwise={<NoAccess />}>{element}</RoleGate>,
                })),
                { path: '*', element: <NotFound /> },
              ],
            },
          ],
        },
      ],
    },
  ]
}

export default function App({ screens = allScreens }: { screens?: Screen[] }) {
  const [client] = useState(newQueryClient)
  const [router] = useState(() => createBrowserRouter(routes(screens)))
  useEffect(() => watchForCrashes(client), [client])
  return (
    <QueryClientProvider client={client}>
      <NotificationsProvider>
        <RouterProvider router={router} />
      </NotificationsProvider>
    </QueryClientProvider>
  )
}
