// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { Link } from 'react-router'
import {
  createVehicle, getExportVehiclesUrl, MeterUnit, SiteLifecycle, updateVehicle, VehicleLifecycle, VehicleStatus,
  type NewVehicle, type Site, type Vehicle, type VehicleType,
} from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { Form, isFilled, SelectField, TextField, type Option } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useLocalList, type Column } from '../../components/Table.tsx'
import { contains, siteOptions, useSites, useVehicles, useVehicleTypes, vehiclesKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'

type Open = { dialog: 'add' } | { dialog: 'edit' | 'status'; vehicle: Vehicle }

export default function Vehicles() {
  const isAdmin = useIsAdmin()
  const [open, setOpen] = useState<Open | null>(null)
  const [filters, setFilters] = useFilters(['q', 'type', 'site', 'condition', 'status'])
  const vehicles = useVehicles()
  const types = useVehicleTypes()
  const sites = useSites()

  const all = {
    data: types.data && sites.data && vehicles.data, // the rows need all three
    error: vehicles.error ?? types.error ?? sites.error,
    refetch: () => Promise.all([vehicles, types, sites].filter((query) => query.isError).map((query) => query.refetch())),
  }
  const list = useLocalList(all, filters, (vehicle) =>
    contains(filters.q, vehicle.unit_number, vehicle.vin, vehicle.serial_number, vehicle.plate)
    && (!filters.type || vehicle.type_id === filters.type)
    && (!filters.site || vehicle.site_id === filters.site)
    && (!filters.condition || vehicle.vehicle_status === filters.condition)
    && (filters.status === 'all' || vehicle.status === (filters.status || VehicleLifecycle.active)))

  const columns: Column<Vehicle>[] = [
    { header: t('vehicles.unit_number'), cell: (vehicle) => <Link to={`/vehicles/${vehicle.id}`}>{vehicle.unit_number}</Link> },
    { header: t('vehicles.condition'), cell: (vehicle) => <StatusBadge kind="vehicle" value={vehicle.vehicle_status} /> },
    { header: t('vehicles.type'), cell: (vehicle) => nameOf(types.data, vehicle.type_id) },
    { header: t('vehicles.site'), cell: (vehicle) => nameOf(sites.data, vehicle.site_id) },
    {
      header: t('vehicles.vin'),
      cell: (vehicle) => <>{vehicle.vin}{vehicle.warnings.includes('vin_check_digit') && <p className="hint">{t('vehicles.vin_warning')}</p>}</>,
    },
    { header: t('vehicles.serial_number'), cell: (vehicle) => vehicle.serial_number },
    { header: t('vehicles.plate'), cell: (vehicle) => vehicle.plate },
    { header: t('vehicles.meter_unit'), cell: (vehicle) => t(`meter_unit.${vehicle.meter_unit}`) },
  ]
  if (filters.status) columns.push({ header: t('vehicles.status'), cell: (vehicle) => t(`vehicles.${vehicle.status}`) })
  if (isAdmin) {
    columns.push({
      header: t('table.actions'),
      cell: (vehicle) => {
        const unit = vehicle.unit_number
        const isActive = vehicle.status === VehicleLifecycle.active
        return (
          <div className="buttons">
            <button type="button" aria-label={t('vehicles.edit_named', { unit })} onClick={() => setOpen({ dialog: 'edit', vehicle })}>{t('vehicles.edit')}</button>
            <button
              type="button" aria-label={t(isActive ? 'vehicles.retire_named' : 'vehicles.reactivate_named', { unit })}
              onClick={() => setOpen({ dialog: 'status', vehicle })}
            >
              {t(isActive ? 'vehicles.retire' : 'vehicles.reactivate')}
            </button>
          </div>
        )
      },
    })
  }

  const needsSite = sites.data?.every((site) => site.status === SiteLifecycle.retired)
  const needsType = types.data?.length === 0
  return (
    <Page
      title={t('vehicles.title')}
      actions={
        <div className="buttons">
          <a className="button" href={getExportVehiclesUrl()} download>{t('vehicles.export')}</a>
          {isAdmin && all.data && !needsSite && !needsType && (
            <>
              <Link className="button" to="/vehicles/import">{t('vehicles.import')}</Link>
              <button type="button" className="primary" onClick={() => setOpen({ dialog: 'add' })}>{t('vehicles.add')}</button>
            </>
          )}
        </div>
      }
    >
      {isAdmin && needsSite && <p className="note"><Link to="/sites">{t('vehicles.needs_site')}</Link></p>}
      {isAdmin && needsType && <p className="note"><Link to="/vehicle-types">{t('vehicles.needs_type')}</Link></p>}
      <Filters
        filters={[
          { name: 'q', label: t('vehicles.search'), type: 'search' },
          { name: 'type', label: t('vehicles.type'), type: 'select', options: named(types.data) },
          { name: 'site', label: t('vehicles.site'), type: 'select', options: siteOptions(sites.data) },
          {
            name: 'condition', label: t('vehicles.condition'), type: 'select',
            options: Object.values(VehicleStatus).map((value) => ({ value, label: t(`status.vehicle.${value}`) })),
          },
          {
            name: 'status', label: t('vehicles.status'), type: 'select', unset: t('vehicles.active'),
            options: [{ value: 'retired', label: t('vehicles.retired') }, { value: 'all', label: t('vehicles.active_and_retired') }],
          },
        ]}
        values={filters} onChange={setFilters}
      />
      <Table
        caption={t('vehicles.title')} list={list} columns={columns}
        empty={vehicles.data?.length === 0 && <EmptyState title={t('vehicles.empty')}>{t('vehicles.empty_text')}</EmptyState>}
      />
      {(open?.dialog === 'add' || open?.dialog === 'edit') && (
        <VehicleDialog
          vehicle={open.dialog === 'edit' ? open.vehicle : undefined}
          types={types.data ?? []} sites={sites.data ?? []} onClose={() => setOpen(null)}
        />
      )}
      {open?.dialog === 'status' && <StatusDialog vehicle={open.vehicle} onClose={() => setOpen(null)} />}
    </Page>
  )
}

export function nameOf(rows: { id: string; name: string }[] | undefined, id: string): string | undefined {
  return rows?.find((row) => row.id === id)?.name
}

function named(rows: { id: string; name: string }[] = []): Option[] {
  return rows.map(({ id, name }) => ({ value: id, label: name }))
}

type Values = Required<NewVehicle>

function VehicleDialog({ vehicle, types, sites, onClose }: { vehicle?: Vehicle; types: VehicleType[]; sites: Site[]; onClose: () => void }) {
  const notify = useNotify()
  // A retired vehicle can stay at a retired site.
  const choices = sites.filter(({ id, status }) => status === SiteLifecycle.active || id === vehicle?.site_id)
  const { register, handleSubmit, formState: { errors } } = useForm<Values>({
    defaultValues: vehicle && { ...vehicle, vin: vehicle.vin ?? '', serial_number: vehicle.serial_number ?? '', plate: vehicle.plate ?? '' },
  })
  const save = useSave({
    save: ({ unit_number, type_id, site_id, vin, serial_number, plate, meter_unit }: Values) => {
      const values = { unit_number, type_id, site_id, vin, serial_number, plate, meter_unit } // an empty text removes the value
      return vehicle ? call(updateVehicle(vehicle.id, values)) : call(createVehicle(values))
    },
    refresh: vehiclesKey,
    onSaved: ({ unit_number }) => {
      notify({ tone: 'success', text: t('vehicles.saved', { unit: unit_number }) })
      onClose()
    },
  })
  return (
    <Dialog title={vehicle ? t('vehicles.edit_title') : t('vehicles.add')} onClose={onClose}>
      <Form
        submit={t('form.save')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('vehicles.unit_number')} maxLength={200} error={errors.unit_number?.message} {...register('unit_number', { validate: isFilled })} />
        <SelectField label={t('vehicles.type')} options={named(types)} error={errors.type_id?.message} {...register('type_id', { required: t('form.required') })} />
        <SelectField label={t('vehicles.site')} options={siteOptions(choices)} error={errors.site_id?.message} {...register('site_id', { required: t('form.required') })} />
        <TextField label={t('vehicles.vin')} hint={t('vehicles.vin_hint')} error={errors.vin?.message} {...register('vin', { validate: checkVin })} />
        <TextField label={t('vehicles.serial_number')} maxLength={200} error={errors.serial_number?.message} {...register('serial_number')} />
        <TextField label={t('vehicles.plate')} hint={t('vehicles.plate_hint')} maxLength={200} {...register('plate')} />
        <SelectField
          label={t('vehicles.meter_unit')} options={Object.values(MeterUnit).map((value) => ({ value, label: t(`meter_unit.${value}`) }))}
          error={errors.meter_unit?.message} {...register('meter_unit', { required: t('form.required') })}
        />
      </Form>
    </Dialog>
  )
}

/** The server's rules, checked here to show the message beside the field. */
function checkVin(vin: string, { serial_number }: Values): true | string {
  if (!vin.trim()) return serial_number.trim() !== '' || t('vehicles.vin_or_serial')
  return /^[A-HJ-NPR-Z0-9]{17}$/i.test(vin.trim()) || t('vehicles.vin_format')
}

function StatusDialog({ vehicle, onClose }: { vehicle: Vehicle; onClose: () => void }) {
  const notify = useNotify()
  const unit = vehicle.unit_number
  const retires = vehicle.status === VehicleLifecycle.active
  const save = useSave({
    save: () => call(updateVehicle(vehicle.id, { status: retires ? 'retired' : 'active' })),
    refresh: vehiclesKey,
    onSaved: () => notify({ tone: 'success', text: t(retires ? 'vehicles.is_retired' : 'vehicles.is_reactivated', { unit }) }),
  })
  return (
    <Confirm
      title={t(retires ? 'vehicles.retire_named' : 'vehicles.reactivate_named', { unit })}
      text={t(retires ? 'vehicles.retire_text' : 'vehicles.reactivate_text', { unit })}
      action={t(retires ? 'vehicles.retire' : 'vehicles.reactivate')}
      save={save} onClose={onClose}
    />
  )
}
