// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { createVehicleType, InspectionType, RuleSet, updateVehicleType, type NewVehicleType, type VehicleType } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { Filters, useFilters } from '../../components/Filters.tsx'
import { CheckboxField, CheckboxGroup, Form, isFilled, SelectField, TextField } from '../../components/Form.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useLocalList } from '../../components/Table.tsx'
import { contains, useVehicleTypes, vehicleTypesKey } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { useIsAdmin } from '../../session.ts'
import Page from '../../shell/Page.tsx'
import { t } from '../../text/index.ts'

// In the order of a day's work, which the server does not keep.
const inspectionTypes = Object.values(InspectionType)

function towing({ can_tow: tows, can_be_towed: towed }: VehicleType): string {
  if (tows && towed) return t('vehicle_types.tows_and_towed')
  if (tows) return t('vehicle_types.tows')
  return t(towed ? 'vehicle_types.towed' : 'vehicle_types.no_towing')
}

export default function VehicleTypes() {
  const isAdmin = useIsAdmin()
  const [editing, setEditing] = useState<VehicleType | 'new' | null>(null)
  const [filters, setFilters] = useFilters(['q'])
  const types = useVehicleTypes()
  const list = useLocalList(types, filters, (type) => contains(filters.q, type.name))
  return (
    <Page
      title={t('vehicle_types.title')}
      actions={isAdmin && <button type="button" className="primary" onClick={() => setEditing('new')}>{t('vehicle_types.add')}</button>}
    >
      <Filters filters={[{ name: 'q', label: t('vehicle_types.search'), type: 'search' }]} values={filters} onChange={setFilters} />
      <Table
        caption={t('vehicle_types.title')} list={list}
        empty={types.data?.length === 0 && <EmptyState title={t('vehicle_types.empty')}>{t('vehicle_types.empty_text')}</EmptyState>}
        columns={[
          { header: t('vehicle_types.name'), cell: (type) => type.name },
          {
            header: t('vehicle_types.inspections'),
            cell: (type) => inspectionTypes.filter((i) => type.inspection_types.includes(i)).map((i) => t(`inspection_type.${i}`)).join(', '),
          },
          { header: t('vehicle_types.rule_set'), cell: (type) => t(`rule_set.${type.rule_set}`) },
          { header: t('vehicle_types.towing'), cell: towing },
          ...(isAdmin ? [{
            header: t('table.actions'),
            cell: (type: VehicleType) => (
              <button type="button" aria-label={t('vehicle_types.edit_named', { name: type.name })} onClick={() => setEditing(type)}>
                {t('vehicle_types.edit')}
              </button>
            ),
          }] : []),
        ]}
      />
      {editing && <VehicleTypeDialog type={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
    </Page>
  )
}

function VehicleTypeDialog({ type, onClose }: { type?: VehicleType; onClose: () => void }) {
  const notify = useNotify()
  const { register, handleSubmit, formState: { errors } } = useForm<NewVehicleType>({
    defaultValues: {
      name: type?.name, inspection_types: type?.inspection_types ?? [], rule_set: type?.rule_set,
      can_tow: type?.can_tow ?? false, can_be_towed: type?.can_be_towed ?? false,
    },
  })
  const save = useSave({
    save: (values: NewVehicleType) => (type ? call(updateVehicleType(type.id, values)) : call(createVehicleType(values))),
    refresh: vehicleTypesKey,
    onSaved: ({ name }) => notify({ tone: 'success', text: t('vehicle_types.saved', { name }) }),
  })
  return (
    <Dialog title={type ? t('vehicle_types.edit_title') : t('vehicle_types.add')} onClose={onClose}>
      <Form
        submit={t('form.save')} busy={save.isPending} error={save.error} onSubmit={handleSubmit((values) => save.mutate(values, { onSuccess: onClose }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('vehicle_types.name')} maxLength={200} error={errors.name?.message} {...register('name', { validate: isFilled })} />
        <CheckboxGroup
          label={t('vehicle_types.inspections')} hint={t('vehicle_types.inspections_hint')}
          options={inspectionTypes.map((value) => ({ value, label: t(`inspection_type.${value}`) }))}
          error={errors.inspection_types?.message} {...register('inspection_types', { required: t('form.choose_some') })}
        />
        <SelectField
          label={t('vehicle_types.rule_set')} hint={t('vehicle_types.rule_set_hint')}
          options={Object.values(RuleSet).map((value) => ({ value, label: t(`rule_set.${value}`) }))}
          error={errors.rule_set?.message} {...register('rule_set', { required: t('form.required') })}
        />
        <CheckboxField label={t('vehicle_types.can_tow')} hint={t('vehicle_types.can_tow_hint')} {...register('can_tow')} />
        <CheckboxField label={t('vehicle_types.can_be_towed')} hint={t('vehicle_types.can_be_towed_hint')} {...register('can_be_towed')} />
      </Form>
    </Dialog>
  )
}
