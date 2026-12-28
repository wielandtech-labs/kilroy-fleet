// SPDX-License-Identifier: AGPL-3.0-or-later

// What a template says to inspect, in the form that the editor changes. Nothing here changes
// what it is given; every function returns new content.
import { FmcsaItem, type NotApplicableItem, type RuleSet, type TemplateComponent, type TemplateDraftContent, type TemplateZone } from '../../api/client.gen.ts'

export interface Component extends Omit<TemplateComponent, 'id' | 'fmcsa_items'> {
  /** Stays the same while the editor is open. */
  key: string
  /** Given by the server on the first save. */
  id?: string
  fmcsa_items: FmcsaItem[]
}

export interface Zone extends Omit<TemplateZone, 'id' | 'components'> {
  key: string
  id?: string
  components: Component[]
}

export interface Content {
  zones: Zone[]
  not_applicable_items: NotApplicableItem[]
}

/** The part that drafts and versions have in common. */
export interface Stored {
  zones: TemplateZone[]
  not_applicable_items?: NotApplicableItem[]
}

let lastKey = 0
export const newKey = () => `new-${++lastKey}`

export function toContent({ zones, not_applicable_items = [] }: Stored): Content {
  return {
    zones: zones.map((zone) => ({
      ...zone, key: zone.id,
      components: zone.components.map((component) => ({ ...component, key: component.id, fmcsa_items: component.fmcsa_items ?? [] })),
    })),
    not_applicable_items,
  }
}

/** What the server is sent when the content is saved. */
export function toInput({ zones, not_applicable_items }: Content): Omit<TemplateDraftContent, 'revision'> {
  return {
    zones: zones.map(({ id, name, requires_scan, components }) => ({
      id, name, requires_scan,
      components: components.map((c) => ({
        id: c.id, name: c.name, instructions: c.instructions, allowed_answers: c.allowed_answers,
        defect_needs_photo: c.defect_needs_photo, default_severity: c.default_severity, fmcsa_items: c.fmcsa_items,
      })),
    })),
    not_applicable_items: not_applicable_items.map(({ item, reason }) => ({ item, reason })),
  }
}

export function isSame(a: Content, b: Content): boolean {
  return JSON.stringify(toInput(a)) === JSON.stringify(toInput(b))
}

/** Whether there is something to inspect in every zone, which publishing needs. */
export function isComplete({ zones }: Content): boolean {
  return zones.length > 0 && zones.every((zone) => zone.components.length > 0)
}

/** Whether two names count as one. The server compares names in the same way. */
export function isSameName(a: string, b: string): boolean {
  return a.trim().toLowerCase() === b.trim().toLowerCase()
}

/** Puts the item before the one with the given key, or last without one. */
export function place<T extends { key: string }>(list: T[], item: T, before?: string): T[] {
  if (item.key === before) return list
  const others = list.filter(({ key }) => key !== item.key)
  const index = others.findIndex(({ key }) => key === before)
  return index < 0 ? [...others, item] : others.toSpliced(index, 0, item)
}

export function findZone({ zones }: Content, componentKey: string): Zone | undefined {
  return zones.find((zone) => zone.components.some(({ key }) => key === componentKey))
}

/** Puts a component, which can be new, changed or from another zone, into a zone. */
export function placeComponent(content: Content, component: Component, zoneKey: string, before?: string): Content {
  const zones = content.zones.map((zone) => ({
    ...zone,
    components: zone.key === zoneKey
      ? place(zone.components, component, before)
      : zone.components.filter(({ key }) => key !== component.key),
  }))
  // An item that a component covers cannot also be marked as not applicable.
  const not_applicable_items = content.not_applicable_items.filter(({ item }) => !component.fmcsa_items.includes(item))
  return { zones, not_applicable_items }
}

/** Replaces a component where it is, or puts it last in another zone. */
export function saveComponent(content: Content, component: Component, zoneKey: string): Content {
  const siblings = content.zones.find(({ key }) => key === zoneKey)?.components ?? []
  const index = siblings.findIndex(({ key }) => key === component.key)
  return placeComponent(content, component, zoneKey, index < 0 ? undefined : siblings[index + 1]?.key)
}

export function withoutComponent(content: Content, componentKey: string): Content {
  return {
    ...content,
    zones: content.zones.map((zone) => ({ ...zone, components: zone.components.filter(({ key }) => key !== componentKey) })),
  }
}

/** The FMCSA items, in the order of the rule, that no component covers and that are not marked as not applicable. */
export function uncoveredItems({ zones, not_applicable_items }: Content): FmcsaItem[] {
  const handled = new Set([
    ...zones.flatMap((zone) => zone.components.flatMap((component) => component.fmcsa_items)),
    ...not_applicable_items.map(({ item }) => item),
  ])
  return Object.values(FmcsaItem).filter((item) => !handled.has(item))
}

/** Publishing without a rule set leaves the FMCSA items out. */
export function asPublished(content: Content, rules: RuleSet): Content {
  if (rules !== 'none') return content
  return {
    zones: content.zones.map((zone) => ({ ...zone, components: zone.components.map((component) => ({ ...component, fmcsa_items: [] })) })),
    not_applicable_items: [],
  }
}

/** Fills in the IDs that the server gave to what was sent. Anything added since then has none yet. */
export function withSavedIds(content: Content, sent: Content, saved: Stored): Content {
  const ids = new Map<string, string>()
  sent.zones.forEach((zone, i) => {
    ids.set(zone.key, saved.zones[i].id)
    zone.components.forEach((component, j) => ids.set(component.key, saved.zones[i].components[j].id))
  })
  return {
    ...content,
    zones: content.zones.map((zone) => ({
      ...zone, id: ids.get(zone.key) ?? zone.id,
      components: zone.components.map((component) => ({ ...component, id: ids.get(component.key) ?? component.id })),
    })),
  }
}

/**
 * Gives zones and components that only this draft has the ID of the one with the same name in
 * another template of the vehicle type, so that one tag serves both inspections and a defect
 * is recognized in both. Components must also be in a zone of the same name. An ID that those
 * templates use for two names is left alone. Imported starter templates follow the same rule.
 */
export function withSharedIds(content: Content, others: Stored[]): Content {
  const nameOf = (...names: string[]) => JSON.stringify(names.map((name) => name.trim().toLowerCase()))
  const ids = new Map<string, string>()
  const names = new Map<string, string>()
  const ambiguous = new Set<string>()
  const note = (name: string, id: string) => {
    if (!ids.has(name)) ids.set(name, id)
    if (names.has(id) && names.get(id) !== name) ambiguous.add(id)
    names.set(id, name)
  }
  for (const zone of others.flatMap(({ zones }) => zones)) {
    note(nameOf(zone.name), zone.id)
    for (const component of zone.components) note(nameOf(zone.name, component.name), component.id)
  }

  const used = new Set(content.zones.flatMap((zone) => [zone.id, ...zone.components.map(({ id }) => id)]))
  const idFor = (name: string, own?: string) => {
    const shared = ids.get(name)
    if (own && names.has(own) || !shared || ambiguous.has(shared) || used.has(shared)) return own
    used.add(shared)
    return shared
  }
  return {
    ...content,
    zones: content.zones.map((zone) => ({
      ...zone, id: idFor(nameOf(zone.name), zone.id),
      components: zone.components.map((component) => ({ ...component, id: idFor(nameOf(zone.name, component.name), component.id) })),
    })),
  }
}
