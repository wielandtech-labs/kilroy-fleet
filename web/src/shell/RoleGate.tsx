// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import { canOpen, useSession, type Access } from '../session.ts'

interface Props extends Access {
  otherwise?: ReactNode
  children: ReactNode
}

/** Shows its content only to users with one of the roles or the permission, and to admins. */
export default function RoleGate({ roles, permission, otherwise = null, children }: Props) {
  const { data: user } = useSession()
  return user && canOpen(user, { roles, permission }) ? children : otherwise
}
