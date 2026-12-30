// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { Link } from 'react-router'
import type { Vehicle, VehicleZone } from '../../api/client.gen.ts'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useLocalList, type Column } from '../../components/Table.tsx'
import { contains, siteOptions, useSites, useVehicles, useVehicleTypes, useVehicleZones } from '../../lists.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'
import { AssignDialog, PrintDialog, RetireDialog, hasCode, tagCode } from './dialogs.tsx'

interface Row {
  id: string
  vehicle: Vehicle
  zone: VehicleZone
}
type Open = { dialog: 'assign' | 'retire'; row: Row } | { dialog: 'print' }

/** Shows which zones have a tag. At first, only those that need one and have none that works. */
export default function Tags() {
  const isAdmin = useIsAdmin()
  const [open, setOpen] = useState<Open | null>(null)
  const [filters, setFilters] = useFilters(['q', 'site', 'type', 'show'])
  const queries = { zones: useVehicleZones(), vehicles: useVehicles(), sites: useSites(), types: useVehicleTypes() }
  const zones = queries.zones.data
  const vehicles = queries.vehicles.data
  const sites = queries.sites.data
  const types = queries.types.data

  const byVehicle = new Map(zones?.map((entry) => [entry.vehicle_id, entry.zones]))
  const rows = zones && vehicles && sites && types && vehicles.flatMap((vehicle) =>
    (byVehicle.get(vehicle.id) ?? []).map((zone): Row => ({ id: `${vehicle.id} ${zone.zone_id}`, vehicle, zone })))
  const all = {
    data: rows,
    error: Object.values(queries).find((query) => query.error)?.error ?? null,
    refetch: () => Promise.all(Object.values(queries).filter((query) => query.isError).map((query) => query.refetch())),
  }
  const isWanted = ({ vehicle, zone }: Row) =>
    (contains(filters.q, vehicle.unit_number, zone.name) || (!!zone.tag && hasCode(zone.tag, filters.q)))
    && (!filters.site || vehicle.site_id === filters.site)
    && (!filters.type || vehicle.type_id === filters.type)
  const isShown = ({ zone }: Row) => {
    if (filters.show === 'all') return true
    return filters.show === 'tagged' ? !!zone.tag : zone.requires_scan && zone.tag?.status !== 'active'
  }
  const list = useLocalList(all, filters, (row) => isWanted(row) && isShown(row))
  const withoutZones = zones?.filter((entry) => entry.zones.length === 0).length ?? 0

  const columns: Column<Row>[] = [
    { header: t('vehicles.unit_number'), cell: ({ vehicle }) => vehicle.unit_number },
    {
      header: t('tags.zone'),
      cell: ({ vehicle, zone }) => (
        <>
          {zone.name}
          {!zone.in_use ? <p className="hint">{t(vehicle.status === 'retired' ? 'tags.vehicle_retired' : 'tags.not_in_use')}</p> : !zone.requires_scan && <p className="hint">{t('tags.no_scan')}</p>}
        </>
      ),
    },
    { header: t('vehicles.site'), cell: ({ vehicle }) => sites?.find((site) => site.id === vehicle.site_id)?.name },
    {
      header: t('tags.tag'),
      cell: ({ zone: { tag } }) => (tag ? <><StatusBadge kind="tag" value={tag.status} /> {tagCode(tag)}</> : t('tags.none')),
    },
  ]
  if (isAdmin) {
    columns.push({
      header: t('table.actions'),
      cell: (row) => {
        const { zone } = row
        const names = { unit: row.vehicle.unit_number, zone: zone.name }
        return (
          <div className="buttons">
            {zone.in_use && (
              <button
                type="button" aria-label={t(zone.tag ? 'tags.replace_named' : 'tags.assign_named', names)}
                onClick={() => setOpen({ dialog: 'assign', row })}
              >
                {t(zone.tag ? 'tags.replace' : 'tags.assign')}
              </button>
            )}
            {zone.tag && (
              <button type="button" aria-label={t('tags.retire_named', names)} onClick={() => setOpen({ dialog: 'retire', row })}>
                {t('tags.retire')}
              </button>
            )}
          </div>
        )
      },
    })
  }

  return (
    <Page
      title={t('tags.title')}
      actions={
        <div className="buttons">
          <Link className="button" to="/tags/problems">{t('tag_problems.title')}</Link>
          {isAdmin && <Link className="button" to="/tags/spare">{t('spare.title')}</Link>}
          {isAdmin && rows && <button type="button" onClick={() => setOpen({ dialog: 'print' })}>{t('tags.print')}</button>}
        </div>
      }
    >
      {withoutZones > 0 && <p className="note">{t('tags.without_zones', { count: withoutZones })}</p>}
      <Filters
        filters={[
          { name: 'q', label: t('tags.search'), type: 'search' },
          { name: 'type', label: t('vehicles.type'), type: 'select', options: named(types) },
          { name: 'site', label: t('vehicles.site'), type: 'select', options: siteOptions(sites) },
          {
            name: 'show', label: t('tags.show'), type: 'select', unset: t('tags.missing'),
            options: [{ value: 'tagged', label: t('tags.tagged') }, { value: 'all', label: t('tags.all') }],
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('tags.title')} list={list} columns={columns}
        empty={rows?.length === 0
          ? <EmptyState title={t('tags.empty')}>{t('tags.empty_text')}</EmptyState>
          : !filters.show && <EmptyState title={t('tags.all_tagged')}>{t('tags.all_tagged_text')}</EmptyState>}
      />
      {open?.dialog === 'assign' && <AssignDialog {...open.row} onClose={() => setOpen(null)} />}
      {open?.dialog === 'retire' && (
        <RetireDialog
          tag={open.row.zone.tag!} title={t('tags.retire_named', { unit: open.row.vehicle.unit_number, zone: open.row.zone.name })}
          onClose={() => setOpen(null)}
        />
      )}
      {open?.dialog === 'print' && (
        <PrintDialog
          tags={(rows ?? []).filter(isWanted).flatMap(({ vehicle, zone }) => (vehicle.status === 'active' && zone.tag?.status === 'active' ? [zone.tag] : []))}
          note={t('tags.print_filters')} onClose={() => setOpen(null)}
        />
      )}
    </Page>
  )
}

function named(rows: { id: string; name: string }[] = []) {
  return rows.map(({ id, name }) => ({ value: id, label: name }))
}
