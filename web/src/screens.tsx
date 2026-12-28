// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import type { Role } from './api/client.gen.ts'
import Home from './pages/Home.tsx'
import { t } from './text/index.ts'

export interface Screen {
  /** The address, such as /vehicles/:vehicleId. */
  path: string
  /** Who can open it. Admins always can. The server checks again on every request. */
  roles: Role[]
  /** Its name in the main menu. Leave it out for a screen that is reached another way. */
  menu?: string
  element: ReactNode
}

/** Every screen for people who are signed in, in the order of the main menu. */
export const screens: Screen[] = [
  { path: '/', roles: ['manager', 'mechanic'], menu: t('nav.home'), element: <Home /> },
]
