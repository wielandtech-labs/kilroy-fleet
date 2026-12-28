// SPDX-License-Identifier: AGPL-3.0-or-later
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { Link, useParams } from 'react-router'
import {
  getVehicle, listDefects, listVehicleHolds, placeVehicleHold, releaseVehicleHold, type Defect, type Vehicle, type VehicleHold,
} from '../../api/client.gen.ts'
import { call, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Form, isFilled, TextAreaField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import Pending from '../../components/Pending.tsx'
import StatusBadge from '../../components/StatusBadge.tsx'
import { Table, useList, useLocalList } from '../../components/Table.tsx'
import { limit, readAll, usePeople, useSites, useVehicleTypes, vehiclesKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { hasRole, useSession } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'
import { NotFound } from '../NotFound.tsx'
import { nameOf } from './Vehicles.tsx'

/** One vehicle: whether it can be used and why not, its open defects and its holds. */
export default function VehiclePage() {
  const { vehicleId = '' } = useParams()
  const vehicle = useQuery({ queryKey: [...vehiclesKey, vehicleId], queryFn: () => call(getVehicle(vehicleId)) })
  if (vehicle.data) return <Details key={vehicleId} vehicle={vehicle.data} />
  // An address that holds no ID at all is a bad request.
  if (hasCode(vehicle.error, 'not_found') || hasCode(vehicle.error, 'bad_request')) return <NotFound />
  return (
    <Page title={t('vehicles.title')}>
      <Pending error={vehicle.error} retry={vehicle.refetch} />
    </Page>
  )
}

function Details({ vehicle }: { vehicle: Vehicle }) {
  const { data: user } = useSession()
  const types = useVehicleTypes()
  const sites = useSites()
  const defects = useQuery({
    queryKey: [...vehiclesKey, vehicle.id, 'defects'],
    queryFn: () => readAll((cursor) => call(listDefects({ vehicle_id: vehicle.id, status: ['open', 'in_progress', 'waiting_parts'], limit, cursor }))),
  })
  const [dialog, setDialog] = useState<{ release?: VehicleHold } | null>(null)
  const { hold } = vehicle
  const isManager = !!user && hasRole(user, ['manager'])
  const safety = defects.data?.filter(({ severity }) => severity === 'safety').length ?? 0
  return (
    <Page
      title={vehicle.unit_number}
      actions={isManager && (hold
        ? <button type="button" onClick={() => setDialog({ release: hold })}>{t('holds.release')}</button>
        : vehicle.status === 'active' && <button type="button" onClick={() => setDialog({})}>{t('holds.place')}</button>)}
    >
      {vehicle.status === 'retired' && <p className="note">{t('vehicle.retired')}</p>}
      {vehicle.vehicle_status === 'do_not_operate' && (
        <div className="note danger">
          <p>{t('vehicle.do_not_operate')}</p>
          <ul>
            {hold && <li>{t('vehicle.because_hold', { reason: hold.reason })}</li>}
            {safety > 0 && <li>{t('vehicle.because_defects', { count: safety })}</li>}
          </ul>
        </div>
      )}
      <div className="card">
        <dl className="details">
          <div><dt>{t('vehicles.condition')}</dt><dd><StatusBadge kind="vehicle" value={vehicle.vehicle_status} /></dd></div>
          <div><dt>{t('vehicles.type')}</dt><dd>{nameOf(types.data, vehicle.type_id)}</dd></div>
          <div><dt>{t('vehicles.site')}</dt><dd>{nameOf(sites.data, vehicle.site_id)}</dd></div>
          {vehicle.vin && <div><dt>{t('vehicles.vin')}</dt><dd>{vehicle.vin}</dd></div>}
          {vehicle.serial_number && <div><dt>{t('vehicles.serial_number')}</dt><dd>{vehicle.serial_number}</dd></div>}
          {vehicle.plate && <div><dt>{t('vehicles.plate')}</dt><dd>{vehicle.plate}</dd></div>}
        </dl>
      </div>
      <OpenDefects defects={defects} />
      <Holds vehicle={vehicle} />
      {dialog && <HoldDialog vehicle={vehicle} release={dialog.release} onClose={() => setDialog(null)} />}
    </Page>
  )
}

function OpenDefects({ defects }: { defects: Parameters<typeof useLocalList<Defect>>[0] }) {
  const list = useLocalList(defects, {}, () => true)
  return (
    <section>
      <h2>{t('vehicle.defects')}</h2>
      <Table
        caption={t('vehicle.defects')} list={list}
        empty={<EmptyState title={t('vehicle.defects_empty')}>{t('vehicle.defects_empty_text')}</EmptyState>}
        columns={[
          { header: t('vehicle.problem'), cell: (defect) => <Link to={`/defects/${defect.id}`}>{defect.note}</Link> },
          {
            header: t('vehicle.component'),
            cell: ({ zone_name: zone, component_name: component }) => zone && component && t('vehicle.component_in', { zone, component }),
          },
          { header: t('vehicle.severity'), cell: (defect) => t(`severity.${defect.severity}`) },
          { header: t('vehicle.defect_status'), cell: (defect) => <StatusBadge kind="defect" value={defect.status} /> },
          { header: t('vehicle.reported'), cell: (defect) => dateTime(defect.reported_at) },
        ]}
      />
    </section>
  )
}

function Holds({ vehicle }: { vehicle: Vehicle }) {
  const people = usePeople()
  const list = useList([...vehiclesKey, vehicle.id, 'holds'], (cursor) => call(listVehicleHolds(vehicle.id, { cursor })))
  const by = (id: string, time: string) => t('holds.by', { name: nameOf(people.data, id) ?? t('holds.someone'), time: dateTime(time) })
  return (
    <section>
      <h2>{t('holds.title')}</h2>
      <Table
        caption={t('holds.title')} list={list}
        empty={<EmptyState title={t('holds.empty')}>{t('holds.empty_text')}</EmptyState>}
        columns={[
          { header: t('holds.reason'), cell: (hold) => hold.reason },
          { header: t('holds.placed_by'), cell: (hold) => by(hold.placed_by, hold.placed_at) },
          {
            header: t('holds.released_by'),
            cell: (hold) => hold.released_by && hold.released_at
              ? <>{by(hold.released_by, hold.released_at)}<p className="hint">{hold.release_reason}</p></>
              : t('holds.current'),
          },
        ]}
      />
    </section>
  )
}

/** Places a hold, or releases the given one. */
function HoldDialog({ vehicle, release, onClose }: { vehicle: Vehicle; release?: VehicleHold; onClose: () => void }) {
  const notify = useNotify()
  const client = useQueryClient()
  const unit = vehicle.unit_number
  const { register, handleSubmit, formState: { errors } } = useForm({ defaultValues: { reason: '' } })
  const save = useSave({
    save: (values: { reason: string }) => (release
      ? call(releaseVehicleHold(vehicle.id, release.id, values))
      : call(placeVehicleHold(vehicle.id, values))),
    refresh: vehiclesKey,
    onSaved: () => notify({ tone: 'success', text: t(release ? 'holds.released' : 'holds.placed', { unit }) }),
  })
  return (
    <Dialog title={t(release ? 'holds.release_title' : 'holds.place_title', { unit })} onClose={onClose}>
      <Form
        submit={t(release ? 'holds.release' : 'holds.place')} busy={save.isPending} error={save.error}
        onSubmit={handleSubmit((values) => save.mutate(values, {
          onSuccess: onClose,
          // Someone else may have changed the hold, which the page then shows.
          onError: () => void client.invalidateQueries({ queryKey: vehiclesKey }),
        }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{t(release ? 'holds.release_text' : 'holds.place_text')}</p>
        <TextAreaField
          label={t('holds.reason')} hint={t(release ? 'holds.release_reason_hint' : 'holds.reason_hint')} maxLength={2000}
          error={errors.reason?.message} {...register('reason', { validate: isFilled })}
        />
      </Form>
    </Dialog>
  )
}
