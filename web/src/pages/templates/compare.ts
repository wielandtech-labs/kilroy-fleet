// SPDX-License-Identifier: AGPL-3.0-or-later
import type { FmcsaItem } from '../../api/client.gen.ts'
import { t } from '../../text/index.ts'
import type { Component, Content, Zone } from './content.ts'

export interface Change {
  text: string
  /** The old and new values, for changes that the text does not describe in full. */
  before?: string
  after?: string
}

/** Lists what changed from one content to another. Zones and components are matched by ID, not by name. */
export function compare(before: Content, after: Content): Change[] {
  const changes: Change[] = []
  const add = (text: string, was?: string, is?: string) => changes.push({ text, before: was, after: is })
  const none = t('changes.none')
  const texts = (was: string, is: string, text: string) => { if (was !== is) add(text, was || none, is || none) }

  const oldZones = byId(before.zones)
  const newZones = byId(after.zones)
  const oldPlaces = places(before)
  const newPlaces = places(after)

  for (const zone of before.zones) {
    if (!newZones.has(idOf(zone))) {
      add(t('changes.zone_removed', { zone: zone.name }), names(zone.components.filter((c) => !newPlaces.has(idOf(c)))) || undefined)
    }
  }
  for (const zone of after.zones) {
    const old = oldZones.get(idOf(zone))
    if (!old) {
      add(t('changes.zone_added', { zone: zone.name }), undefined, names(zone.components.filter((c) => !oldPlaces.has(idOf(c)))) || undefined)
    } else {
      texts(old.name, zone.name, t('changes.zone_renamed'))
      if (old.requires_scan !== zone.requires_scan) add(t(zone.requires_scan ? 'changes.scan_on' : 'changes.scan_off', { zone: zone.name }))
      for (const component of old.components) {
        if (!newPlaces.has(idOf(component))) add(t('changes.component_removed', { zone: zone.name, component: component.name }))
      }
    }
    for (const component of zone.components) {
      const place = oldPlaces.get(idOf(component))
      const label = { zone: zone.name, component: component.name }
      if (!place) {
        if (old) add(t('changes.component_added', label))
        continue
      }
      if (idOf(place.zone) !== idOf(zone)) add(t('changes.component_moved', label), place.zone.name, zone.name)
      const was = place.component
      texts(was.name, component.name, t('changes.component_renamed', { zone: zone.name }))
      texts(was.instructions, component.instructions, t('changes.instructions', label))
      texts(t(`severity.${was.default_severity}`), t(`severity.${component.default_severity}`), t('changes.severity', label))
      if (was.defect_needs_photo !== component.defect_needs_photo) {
        add(t(component.defect_needs_photo ? 'changes.photo_on' : 'changes.photo_off', label))
      }
      const allows = component.allowed_answers.includes('not_applicable')
      if (was.allowed_answers.includes('not_applicable') !== allows) {
        add(t(allows ? 'changes.not_applicable_on' : 'changes.not_applicable_off', label))
      }
      texts(itemNames(was.fmcsa_items), itemNames(component.fmcsa_items), t('changes.fmcsa_items', label))
    }
    if (old && isReordered(old.components, zone.components)) {
      add(t('changes.component_order', { zone: zone.name }), names(old.components), names(zone.components))
    }
  }
  if (isReordered(before.zones, after.zones)) add(t('changes.zone_order'), names(before.zones), names(after.zones))

  const reasons = ({ not_applicable_items }: Content) => new Map(not_applicable_items.map(({ item, reason }) => [item, reason]))
  const oldReasons = reasons(before)
  const newReasons = reasons(after)
  for (const item of new Set([...oldReasons.keys(), ...newReasons.keys()])) {
    texts(oldReasons.get(item) ?? '', newReasons.get(item) ?? '', t('changes.item_reason', { item: t(`fmcsa_item.${item}`) }))
  }
  return changes
}

type Named = { id?: string; key: string; name: string }

const idOf = ({ id, key }: { id?: string; key: string }) => id ?? key
const names = (list: Named[]) => list.map(({ name }) => name).join(', ')

export function itemNames(items: FmcsaItem[]): string {
  return items.map((item) => t(`fmcsa_item.${item}`)).join(', ')
}

function byId<T extends Named>(list: T[]): Map<string, T> {
  return new Map(list.map((item) => [idOf(item), item]))
}

function places({ zones }: Content): Map<string, { zone: Zone; component: Component }> {
  return new Map(zones.flatMap((zone) => zone.components.map((component) => [idOf(component), { zone, component }])))
}

/** Whether those that are in both lists are in a different order. */
function isReordered(before: Named[], after: Named[]): boolean {
  const old = byId(before)
  const now = byId(after)
  const kept = after.filter((item) => old.has(idOf(item)))
  return before.filter((item) => now.has(idOf(item))).some((item, i) => idOf(item) !== idOf(kept[i]))
}
