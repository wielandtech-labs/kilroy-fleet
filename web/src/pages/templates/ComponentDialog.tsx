// SPDX-License-Identifier: AGPL-3.0-or-later
import { useForm } from 'react-hook-form'
import { DefectSeverity, FmcsaItem } from '../../api/client.gen.ts'
import Dialog from '../../components/Dialog.tsx'
import { CheckboxField, CheckboxGroup, Form, isFilled, SelectField, TextAreaField, TextField } from '../../components/Form.tsx'
import { t } from '../../text/index.ts'
import { newKey, type Component, type Zone } from './content.ts'

interface Values {
  name: string
  instructions: string
  zone: string
  severity: DefectSeverity | ''
  photo: boolean
  not_applicable: boolean
  items: FmcsaItem[]
}

interface Props {
  /** Leave it out for a new one. */
  component?: Component
  zoneKey: string
  zones: Zone[]
  /** Whether to ask which FMCSA items it covers. */
  checked: boolean
  onSave: (component: Component, zoneKey: string) => void
  onClose: () => void
}

export default function ComponentDialog({ component, zoneKey, zones, checked, onSave, onClose }: Props) {
  const { register, handleSubmit, formState: { errors } } = useForm<Values>({
    defaultValues: {
      name: component?.name ?? '', instructions: component?.instructions ?? '', zone: zoneKey,
      severity: component?.default_severity ?? '', photo: component?.defect_needs_photo ?? false,
      not_applicable: component?.allowed_answers.includes('not_applicable') ?? false, items: component?.fmcsa_items ?? [],
    },
  })
  const submit = (values: Values) => onSave({
    key: component?.key ?? newKey(), id: component?.id,
    name: values.name.trim(), instructions: values.instructions.trim(),
    // Sorted, as the server returns them.
    allowed_answers: values.not_applicable ? ['defect', 'not_applicable', 'ok'] : ['defect', 'ok'],
    defect_needs_photo: values.photo, default_severity: values.severity as DefectSeverity,
    fmcsa_items: checked ? [...values.items].sort() : component?.fmcsa_items ?? [],
  }, values.zone)
  return (
    <Dialog title={component ? t('templates.edit_component') : t('templates.add_component')} onClose={onClose}>
      <Form
        submit={component ? t('templates.apply') : t('templates.add')} busy={false} onSubmit={handleSubmit(submit)}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField label={t('templates.component_name')} hint={t('templates.component_name_hint')} maxLength={200} error={errors.name?.message} {...register('name', { validate: isFilled })} />
        <TextAreaField label={t('templates.instructions')} hint={t('templates.instructions_hint')} maxLength={2000} {...register('instructions')} />
        <SelectField
          label={t('templates.zone')} options={zones.map((zone) => ({ value: zone.key, label: zone.name }))}
          error={errors.zone?.message} {...register('zone', { required: t('form.required') })}
        />
        <SelectField
          label={t('templates.severity')} hint={t('templates.severity_hint')}
          options={Object.values(DefectSeverity).map((value) => ({ value, label: t(`severity.${value}`) }))}
          error={errors.severity?.message} {...register('severity', { required: t('form.required') })}
        />
        <CheckboxField label={t('templates.photo')} {...register('photo')} />
        <CheckboxField label={t('templates.allow_not_applicable')} hint={t('templates.allow_not_applicable_hint')} {...register('not_applicable')} />
        {checked && (
          <CheckboxGroup
            label={t('templates.items')} hint={t('templates.items_hint')}
            options={Object.values(FmcsaItem).map((value) => ({ value, label: t(`fmcsa_item.${value}`) }))} {...register('items')}
          />
        )}
      </Form>
    </Dialog>
  )
}
