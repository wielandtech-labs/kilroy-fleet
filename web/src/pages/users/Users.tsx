// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Role } from '../../api/client.gen.ts'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { contains, useUsers } from '../../lists.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import UserDialog, { roleNames, roleOptions } from './UserDialog.tsx'

export default function Users() {
  const navigate = useNavigate()
  const notify = useNotify()
  const [isAdding, setAdding] = useState(false)
  const [filters, setFilters] = useFilters(['q', 'role', 'status'])
  const list = useLocalList(useUsers(), filters, (user) =>
    contains(filters.q, user.name, user.email)
    && (!filters.role || user.roles.includes(filters.role as Role))
    && (filters.status === 'all' || user.active === (filters.status !== 'deactivated')))
  return (
    <Page title={t('users.title')} actions={<button type="button" className="primary" onClick={() => setAdding(true)}>{t('users.add')}</button>}>
      <Filters
        filters={[
          { name: 'q', label: t('users.search'), type: 'search' },
          { name: 'role', label: t('users.roles'), type: 'select', options: roleOptions },
          {
            name: 'status', label: t('users.status'), type: 'select', unset: t('users.active'),
            options: [{ value: 'deactivated', label: t('users.deactivated') }, { value: 'all', label: t('users.active_and_deactivated') }],
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('users.title')} list={list}
        columns={[
          { header: t('users.name'), cell: (user) => <Link to={`/users/${user.id}`}>{user.name}</Link> },
          { header: t('users.email'), cell: (user) => user.email },
          { header: t('users.roles'), cell: (user) => roleNames(user) },
          { header: t('users.certify'), cell: (user) => t(user.permissions.includes('certify_repairs') ? 'users.yes' : 'users.no') },
          { header: t('users.status'), cell: (user) => t(user.active ? 'users.active' : 'users.deactivated') },
        ]}
      />
      {isAdding && (
        <UserDialog
          onClose={() => setAdding(false)}
          onSaved={async (user) => {
            notify({ tone: 'success', text: t('users.added', { name: user.name }) })
            await navigate(`/users/${user.id}`)
          }}
        />
      )}
    </Page>
  )
}
