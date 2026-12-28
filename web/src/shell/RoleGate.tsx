// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import type { Role } from '../api/client.gen.ts'
import { hasRole, useSession } from '../session.ts'

interface Props {
  roles: Role[]
  otherwise?: ReactNode
  children: ReactNode
}

/** Shows its content only to users with one of the roles, and to admins. */
export default function RoleGate({ roles, otherwise = null, children }: Props) {
  const { data: user } = useSession()
  return user && hasRole(user, roles) ? children : otherwise
}
