// SPDX-License-Identifier: AGPL-3.0-or-later
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { useForm } from 'react-hook-form'
import Confirm from '../../components/Confirm.tsx'
import Dialog from '../../components/Dialog.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { CheckboxField, Form, isFilled, TextField } from '../../components/Form.tsx'
import { t } from '../../text/index.ts'
import ComponentDialog from './ComponentDialog.tsx'
import ComponentSummary from './ComponentSummary.tsx'
import {
  findZone, isSameName, newKey, place, placeComponent, saveComponent, withoutComponent, type Component, type Zone,
} from './content.ts'
import type { EditProps } from './Coverage.tsx'

type Open =
  | { dialog: 'zone' | 'remove-zone'; zone: Zone }
  | { dialog: 'new-zone' }
  | { dialog: 'component'; zone: Zone; component?: Component }
  | { dialog: 'remove-component'; component: Component }

interface Dragged {
  kind: 'zone' | 'component'
  key: string
}
/** Where the dragged item would go: before or after another one, or into a zone. */
interface Target {
  kind: 'zone' | 'component'
  key: string
  side: 'before' | 'after' | 'into'
}

/** The zones and their components, which can be reordered by dragging or with buttons. */
export default function ZoneEditor({ content, checked, onChange, onFormOpen }: EditProps) {
  const [open, setOpenState] = useState<Open | null>(null)
  const [status, setStatus] = useState('')
  const [dragged, setDragged] = useState<Dragged | null>(null)
  const [target, setTarget] = useState<Target | null>(null)
  const { zones } = content

  const setOpen = (next: Open | null) => {
    setOpenState(next)
    onFormOpen(next !== null && !next.dialog.startsWith('remove'))
  }

  // An element that leaves the page, or its zone, takes the keyboard's place with it.
  const focusNext = useRef<string | null>(null)
  useEffect(() => {
    if (!focusNext.current) return
    document.getElementById(focusNext.current)?.focus()
    focusNext.current = null
  })

  function moveZone(zone: Zone, before?: string) {
    const moved = place(zones, zone, before)
    onChange((now) => ({ ...now, zones: place(now.zones, zone, before) }))
    setStatus(t('templates.zone_moved', { zone: zone.name, position: moved.indexOf(zone) + 1, count: moved.length }))
  }
  function moveComponent(component: Component, zone: Zone, before?: string) {
    const moved = place(zone.components, component, before)
    onChange((now) => placeComponent(now, component, zone.key, before))
    setStatus(t('templates.component_moved', { component: component.name, zone: zone.name, position: moved.indexOf(component) + 1, count: moved.length }))
  }

  function drop() {
    setDragged(null)
    setTarget(null)
    if (!dragged || !target) return
    const nextOf = (list: { key: string }[]) => {
      const index = list.findIndex(({ key }) => key === target.key)
      return target.side === 'before' ? target.key : list[index + 1]?.key
    }
    if (dragged.kind === 'zone') {
      const zone = zones.find(({ key }) => key === dragged.key)
      if (zone) moveZone(zone, nextOf(zones))
      return
    }
    const component = zones.flatMap((zone) => zone.components).find(({ key }) => key === dragged.key)
    const zone = target.kind === 'zone' ? zones.find(({ key }) => key === target.key) : findZone(content, target.key)
    if (component && zone) moveComponent(component, zone, target.kind === 'zone' ? undefined : nextOf(zone.components))
  }

  /** Marks where the dragged item would go, if it can go here. */
  function dragOver(event: DragEvent<HTMLElement>, kind: Target['kind'], key: string) {
    if (!dragged || kind === 'component' && dragged.kind === 'zone') return // the zone around it answers
    event.preventDefault()
    event.stopPropagation()
    const { top, height } = event.currentTarget.getBoundingClientRect()
    const half = event.clientY < top + height / 2 ? 'before' : 'after'
    const side = dragged.kind === kind ? half : 'into'
    if (target?.key !== key || target.side !== side) setTarget({ kind, key, side })
  }
  const dropClass = (kind: Target['kind'], key: string) => (target?.kind === kind && target.key === key ? ` drop-${target.side}` : '')
  const grip = (kind: Dragged['kind'], key: string) => (
    <span
      className="grip" draggable aria-hidden="true"
      onDragStart={(event) => {
        event.dataTransfer.setData('text/plain', '') // without data, Firefox does not drag
        event.dataTransfer.effectAllowed = 'move'
        event.dataTransfer.setDragImage(event.currentTarget.closest('li')!, 0, 0)
        setDragged({ kind, key })
      }}
      onDragEnd={() => { setDragged(null); setTarget(null) }}
    >
      ⠿
    </span>
  )

  return (
    <section>
      <h2 id="zones" tabIndex={-1}>{t('templates.zones')}</h2>
      <p className="hint">{t('templates.zones_text')}</p>
      <output className="hidden">{status}</output>
      {zones.length === 0 && <EmptyState title={t('templates.no_zones')}>{t('templates.no_zones_text')}</EmptyState>}
      <ol className="zones">
        {zones.map((zone, i) => (
          // Only a place to drop on. The buttons do the same without a mouse.
          // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
          <li
            key={zone.key} className={`zone${dropClass('zone', zone.key)}`}
            onDragOver={(event) => dragOver(event, 'zone', zone.key)} onDrop={(event) => { event.preventDefault(); drop() }}
          >
            <div className="zone-head">
              {grip('zone', zone.key)}
              <div className="component-text">
                <h3>{zone.name}</h3>
                {!zone.requires_scan && <p className="hint">{t('templates.no_scan')}</p>}
              </div>
              <div className="buttons">
                <MoveButtons
                  name={zone.name}
                  up={i > 0 ? () => moveZone(zone, zones[i - 1].key) : undefined}
                  down={i < zones.length - 1 ? () => moveZone(zone, zones[i + 2]?.key) : undefined}
                />
                <ItemButton label={t('templates.edit')} name={zone.name} onClick={() => setOpen({ dialog: 'zone', zone })} />
                <ItemButton label={t('templates.remove')} name={zone.name} onClick={() => setOpen({ dialog: 'remove-zone', zone })} />
              </div>
            </div>
            {zone.components.length === 0 && <p className="hint">{t('templates.no_components')}</p>}
            <ol className="components">
              {zone.components.map((component, j) => (
                // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
                <li
                  key={component.key} className={dropClass('component', component.key)}
                  onDragOver={(event) => dragOver(event, 'component', component.key)}
                >
                  {grip('component', component.key)}
                  <ComponentSummary component={component} />
                  <div className="buttons">
                    <MoveButtons
                      name={component.name}
                      up={j > 0 ? () => moveComponent(component, zone, zone.components[j - 1].key) : undefined}
                      down={j < zone.components.length - 1 ? () => moveComponent(component, zone, zone.components[j + 2]?.key) : undefined}
                    />
                    <ItemButton
                      id={`edit-${component.key}`} label={t('templates.edit')} name={component.name}
                      onClick={() => setOpen({ dialog: 'component', zone, component })}
                    />
                    <ItemButton
                      label={t('templates.duplicate')} name={component.name}
                      onClick={() => {
                        const copy = { ...component, key: newKey(), id: undefined, name: t('templates.copy_name', { name: component.name }).slice(0, 200) }
                        onChange((now) => placeComponent(now, copy, zone.key, zone.components[j + 1]?.key))
                        setStatus(t('templates.component_added', { component: copy.name, zone: zone.name }))
                      }}
                    />
                    <ItemButton label={t('templates.remove')} name={component.name} onClick={() => setOpen({ dialog: 'remove-component', component })} />
                  </div>
                </li>
              ))}
            </ol>
            <button type="button" aria-label={t('templates.add_component_to', { zone: zone.name })} onClick={() => setOpen({ dialog: 'component', zone })}>
              {t('templates.add_component')}
            </button>
          </li>
        ))}
      </ol>
      <button type="button" onClick={() => setOpen({ dialog: 'new-zone' })}>{t('templates.add_zone')}</button>

      {(open?.dialog === 'zone' || open?.dialog === 'new-zone') && (
        <ZoneDialog
          zone={open.dialog === 'zone' ? open.zone : undefined} zones={zones} onClose={() => setOpen(null)}
          onSave={(values) => {
            onChange((now) => ({
              ...now,
              zones: open.dialog === 'zone'
                ? now.zones.map((zone) => (zone.key === open.zone.key ? { ...zone, ...values } : zone))
                : [...now.zones, { key: newKey(), components: [], ...values }],
            }))
            if (open.dialog === 'new-zone') setStatus(t('templates.zone_added', { zone: values.name }))
            setOpen(null)
          }}
        />
      )}
      {open?.dialog === 'component' && (
        <ComponentDialog
          component={open.component} zoneKey={open.zone.key} zones={zones} checked={checked} onClose={() => setOpen(null)}
          onSave={(component, zoneKey) => {
            const zone = zones.find(({ key }) => key === zoneKey)!
            onChange((now) => saveComponent(now, component, zoneKey))
            if (!open.component) {
              setStatus(t('templates.component_added', { component: component.name, zone: zone.name }))
            } else if (zoneKey !== open.zone.key) {
              focusNext.current = `edit-${component.key}`
              setStatus(t('templates.component_moved', {
                component: component.name, zone: zone.name, position: zone.components.length + 1, count: zone.components.length + 1,
              }))
            }
            setOpen(null)
          }}
        />
      )}
      {open?.dialog === 'remove-zone' && (
        <RemoveDialog
          name={open.zone.name} text={t('templates.remove_zone_text', { count: open.zone.components.length })} onClose={() => setOpen(null)}
          onRemove={() => {
            focusNext.current = 'zones'
            onChange((now) => ({ ...now, zones: now.zones.filter(({ key }) => key !== open.zone.key) }))
          }}
        />
      )}
      {open?.dialog === 'remove-component' && (
        <RemoveDialog
          name={open.component.name} text={t('templates.remove_component_text')} onClose={() => setOpen(null)}
          onRemove={() => {
            focusNext.current = 'zones'
            onChange((now) => withoutComponent(now, open.component.key))
          }}
        />
      )}
    </section>
  )
}

/** A button whose name for screen readers says which item it is for. */
function ItemButton({ id, label, name, onClick, disabled, children }: {
  id?: string; label: string; name: string; onClick?: () => void; disabled?: boolean; children?: ReactNode
}) {
  return (
    <button type="button" id={id} aria-label={t('templates.action_named', { action: label, name })} aria-disabled={disabled} onClick={onClick}>
      {children ?? label}
    </button>
  )
}

/** Not disabled at either end, because that would drop the keyboard's place. */
function MoveButtons({ name, up, down }: { name: string; up?: () => void; down?: () => void }) {
  return (
    <>
      <ItemButton label={t('templates.move_up')} name={name} onClick={up} disabled={!up}>↑</ItemButton>
      <ItemButton label={t('templates.move_down')} name={name} onClick={down} disabled={!down}>↓</ItemButton>
    </>
  )
}

function RemoveDialog({ name, text, onRemove, onClose }: { name: string; text: string; onRemove: () => void; onClose: () => void }) {
  return (
    <Confirm
      title={t('templates.action_named', { action: t('templates.remove'), name })} text={text} action={t('templates.remove')} onClose={onClose}
      save={{ mutate: (_, { onSuccess }) => { onRemove(); onSuccess() }, isPending: false, error: null }}
    />
  )
}

type ZoneValues = Pick<Zone, 'name' | 'requires_scan'>

function ZoneDialog({ zone, zones, onSave, onClose }: { zone?: Zone; zones: Zone[]; onSave: (values: ZoneValues) => void; onClose: () => void }) {
  const { register, handleSubmit, formState: { errors } } = useForm<ZoneValues>({
    defaultValues: { name: zone?.name ?? '', requires_scan: zone?.requires_scan ?? true },
  })
  const isFree = (name: string) =>
    !zones.some((other) => other.key !== zone?.key && isSameName(other.name, name)) || t('templates.zone_name_taken')
  return (
    <Dialog title={zone ? t('templates.edit_zone') : t('templates.add_zone')} onClose={onClose}>
      <Form
        submit={zone ? t('templates.apply') : t('templates.add')} busy={false}
        onSubmit={handleSubmit(({ name, requires_scan }) => onSave({ name: name.trim(), requires_scan }))}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <TextField
          label={t('templates.zone_name')} hint={t('templates.zone_name_hint')} maxLength={200} error={errors.name?.message}
          {...register('name', { validate: { isFilled, isFree } })}
        />
        <CheckboxField label={t('templates.requires_scan')} hint={t('templates.requires_scan_hint')} {...register('requires_scan')} />
      </Form>
    </Dialog>
  )
}
