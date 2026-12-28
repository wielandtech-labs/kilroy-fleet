// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { createSite, SiteLifecycle, updateSite, type NewSite, type Site } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { Form, isFilled, SelectField, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList, type Column } from '../../components/Table.tsx'
import { contains, sitesKey, useSites } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'

type Open = { dialog: 'add' } | { dialog: 'edit' | 'status'; site: Site }

export default function Sites() {
  const isAdmin = useIsAdmin()
  const [open, setOpen] = useState<Open | null>(null)
  const [filters, setFilters] = useFilters(['q', 'status'])
  const sites = useSites()
  const list = useLocalList(sites, filters, (site) =>
    contains(filters.q, site.name, site.time_zone)
    && (filters.status === 'all' || site.status === (filters.status || SiteLifecycle.active)))

  const columns: Column<Site>[] = [
    { header: t('sites.name'), cell: (site) => site.name },
    { header: t('sites.time_zone'), cell: (site) => site.time_zone },
  ]
  if (filters.status) columns.push({ header: t('sites.status'), cell: (site) => t(`sites.${site.status}`) })
  if (isAdmin) {
    columns.push({
      header: t('table.actions'),
      cell: (site) => {
        const { name } = site
        const isActive = site.status === SiteLifecycle.active
        return (
          <div className="buttons">
            <button type="button" aria-label={t('sites.edit_named', { name })} onClick={() => setOpen({ dialog: 'edit', site })}>{t('sites.edit')}</button>
            <button
              type="button" aria-label={t(isActive ? 'sites.retire_named' : 'sites.reactivate_named', { name })}
              onClick={() => setOpen({ dialog: 'status', site })}
            >
              {t(isActive ? 'sites.retire' : 'sites.reactivate')}
            </button>
          </div>
        )
      },
    })
  }

  return (
    <Page
      title={t('sites.title')}
      actions={isAdmin && <button type="button" className="primary" onClick={() => setOpen({ dialog: 'add' })}>{t('sites.add')}</button>}
    >
      <Filters
        filters={[
          { name: 'q', label: t('sites.search'), type: 'search' },
          {
            name: 'status', label: t('sites.status'), type: 'select', unset: t('sites.active'),
            options: [{ value: 'retired', label: t('sites.retired') }, { value: 'all', label: t('sites.active_and_retired') }],
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('sites.title')} list={list} columns={columns}
        empty={sites.data?.length === 0 && <EmptyState title={t('sites.empty')}>{t('sites.empty_text')}</EmptyState>}
      />
      {(open?.dialog === 'add' || open?.dialog === 'edit') && (
        <SiteDialog site={open.dialog === 'edit' ? open.site : undefined} onClose={() => setOpen(null)} />
      )}
      {open?.dialog === 'status' && <StatusDialog site={open.site} onClose={() => setOpen(null)} />}
    </Page>
  )
}

function SiteDialog({ site, onClose }: { site?: Site; onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm<NewSite>({
    defaultValues: { name: site?.name, time_zone: site?.time_zone ?? Intl.DateTimeFormat().resolvedOptions().timeZone },
  })
  const save = useSave({
    save: (values: NewSite) => (site ? call(updateSite(site.id, values)) : call(createSite(values))),
    refresh: sitesKey,
    onSaved: ({ name }) => {
      notify({ tone: 'success', text: t('sites.saved', { name }) })
      onClose()
    },
  })
  return (
    <Dialog title={site ? t('sites.edit_title') : t('sites.add')} onClose={onClose}>
      <Form
        submit={t('form.save')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('sites.name')} maxLength={200} error={errors.name?.message} {...register('name', { validate: isFilled })} />
        <SelectField
          label={t('sites.time_zone')} hint={t('sites.time_zone_hint')} options={timeZones(site?.time_zone)}
          error={errors.time_zone?.message} {...register('time_zone', { required: t('form.required') })}
        />
      </Form>
    </Dialog>
  )
}

/** Every time zone the browser knows, and the site's own, which can go by an older name. */
function timeZones(current?: string) {
  const names = new Set(['UTC', ...Intl.supportedValuesOf('timeZone')])
  if (current) names.add(current)
  return [...names].sort().map((name) => ({ value: name, label: name.replaceAll('_', ' ') }))
}

function StatusDialog({ site, onClose }: { site: Site; onClose: () => void }) {
  const notify = useNotify()
  const { name } = site
  const retires = site.status === SiteLifecycle.active
  const save = useSave({
    save: () => call(updateSite(site.id, { status: retires ? 'retired' : 'active' })),
    refresh: sitesKey,
    onSaved: () => notify({ tone: 'success', text: t(retires ? 'sites.is_retired' : 'sites.is_reactivated', { name }) }),
  })
  return (
    <Confirm
      title={t(retires ? 'sites.retire_named' : 'sites.reactivate_named', { name })}
      text={t(retires ? 'sites.retire_text' : 'sites.reactivate_text', { name })}
      action={t(retires ? 'sites.retire' : 'sites.reactivate')}
      save={save} onClose={onClose}
    />
  )
}
