// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test } from 'vitest'
import type { TemplateComponent, TemplateZone } from '../../api/client.gen.ts'
import { compare } from './compare.ts'
import { asPublished, place, placeComponent, toContent, uncoveredItems, withSavedIds, withSharedIds, type Content } from './content.ts'

const component = (id: string, name: string, changes: Partial<TemplateComponent> = {}): TemplateComponent => ({
  id, name, instructions: '', allowed_answers: ['defect', 'ok'], defect_needs_photo: false, default_severity: 'minor', ...changes,
})
const zone = (id: string, name: string, ...components: TemplateComponent[]): TemplateZone => ({ id, name, requires_scan: true, components })

/** The same content as if it was typed in and never saved. */
function unsaved(content: Content): Content {
  return {
    ...content,
    zones: content.zones.map((z) => ({ ...z, id: undefined, components: z.components.map((c) => ({ ...c, id: undefined })) })),
  }
}
const ids = ({ zones }: Content) => zones.map((z) => [z.id, ...z.components.map((c) => c.id)])

test('place puts an item before another, or last', () => {
  const [a, b, c] = ['a', 'b', 'c'].map((key) => ({ key }))
  expect(place([a, b, c], c, 'a')).toEqual([c, a, b])
  expect(place([a, b, c], a)).toEqual([b, c, a])
  expect(place([a, b, c], b, 'b')).toEqual([a, b, c])
})

test('a component that covers an item ends its mark as not applicable', () => {
  const content = toContent({ zones: [zone('z', 'Cab')], not_applicable_items: [{ item: 'horn', reason: 'None' }, { item: 'wipers', reason: 'None' }] })
  expect(uncoveredItems(content)).toHaveLength(9)
  const [horn] = toContent({ zones: [zone('z', 'Cab', component('c', 'Horn', { fmcsa_items: ['horn', 'mirrors'] }))] }).zones[0].components
  const after = placeComponent(content, horn, 'z')
  expect(after.not_applicable_items.map(({ item }) => item)).toEqual(['wipers'])
  expect(uncoveredItems(after)).toEqual([
    'service_brakes', 'parking_brake', 'steering', 'lights_reflectors', 'tires', 'coupling_devices', 'wheels_rims', 'emergency_equipment',
  ])
})

test('new zones and components take the ID of their namesakes in other templates', () => {
  const others = [{ zones: [zone('front', 'Front', component('tires', 'Tires')), zone('cab', 'Cab', component('horn', 'Horn'))] }]
  const typed = unsaved(toContent({ zones: [zone('1', ' front', component('2', 'TIRES'), component('3', 'Horn')), zone('4', 'Rear')] }))
  // The horn is in another zone, so it is another component.
  expect(ids(withSharedIds(typed, others))).toEqual([['front', 'tires', undefined], [undefined]])

  // An ID is used once, and one that is already shared stays.
  const renamed = toContent({ zones: [zone('front', 'Nose'), zone('own', 'Front'), zone('draft', 'Cab')] })
  expect(ids(withSharedIds(renamed, others))).toEqual([['front'], ['own'], ['cab']])

  // An ID that means two things is not taken.
  const ambiguous = [...others, { zones: [zone('front', 'Bumper')] }]
  expect(ids(withSharedIds(typed, ambiguous))).toEqual([[undefined, 'tires', undefined], [undefined]])
})

test('IDs from a save reach the right items, although they moved in the meantime', () => {
  const sent = unsaved(toContent({ zones: [zone('k1', 'Cab', component('k2', 'Horn'), component('k3', 'Seat')), zone('k4', 'Rear')] }))
  const answer = { zones: [zone('Z1', 'Cab', component('C1', 'Horn'), component('C2', 'Seat')), zone('Z2', 'Rear')] }
  const now = placeComponent(sent, { ...sent.zones[0].components[0], key: 'later' }, 'k1')
  expect(ids(withSavedIds(placeComponent(now, sent.zones[0].components[0], 'k4'), sent, answer))).toEqual([['Z1', 'C2', undefined], ['Z2', 'C1']])
})

test('comparing names every kind of change', () => {
  const before = toContent({
    zones: [
      zone('a', 'Cab', component('1', 'Horn'), component('2', 'Seat'), component('3', 'Belt'), component('4', 'Mirrors')),
      zone('b', 'Rear', component('5', 'Doors')),
      zone('c', 'Front'),
    ],
    not_applicable_items: [{ item: 'steering', reason: 'Old' }],
  })
  const after = toContent({
    zones: [
      { ...zone('c', 'Front', component('1', 'Horn')), requires_scan: false },
      zone(
        'a', 'Driver area', component('3', 'Belts', {
          instructions: 'Pull it.', allowed_answers: ['defect', 'not_applicable', 'ok'], defect_needs_photo: true, default_severity: 'safety', fmcsa_items: ['tires'],
        }), component('2', 'Seat'), component('6', 'Pedals'),
      ),
      zone('d', 'Left side', component('7', 'Tires')),
    ],
  })
  expect(compare(before, before)).toEqual([])
  expect(compare(before, after)).toEqual([
    { text: 'Zone removed: Rear', before: 'Doors' },
    { text: 'Front: no scan needed any more' },
    { text: 'Horn moved to another zone', before: 'Cab', after: 'Front' },
    { text: 'Zone renamed', before: 'Cab', after: 'Driver area' },
    { text: 'Driver area: Mirrors removed' },
    { text: 'Driver area: component renamed', before: 'Belt', after: 'Belts' },
    { text: 'Driver area, Belts: instructions', before: 'None', after: 'Pull it.' },
    { text: 'Driver area, Belts: severity of a defect', before: 'Minor', after: 'Safety-critical' },
    { text: 'Driver area, Belts: a defect now needs a photo' },
    { text: 'Driver area, Belts: can now be answered with “not applicable”' },
    { text: 'Driver area, Belts: FMCSA items', before: 'None', after: 'Tires' },
    { text: 'Driver area: Pedals added' },
    { text: 'Driver area: order of the components', before: 'Horn, Seat, Belt, Mirrors', after: 'Belts, Seat, Pedals' },
    { text: 'Zone added: Left side', after: 'Tires' },
    { text: 'Order of the zones', before: 'Cab, Rear, Front', after: 'Front, Driver area, Left side' },
    { text: 'Steering: reason why it is not applicable', before: 'Old', after: 'None' },
  ])
})

test('without a rule set, publishing leaves the FMCSA items out', () => {
  const content = toContent({ zones: [zone('a', 'Cab', component('1', 'Horn', { fmcsa_items: ['horn'] }))], not_applicable_items: [{ item: 'tires', reason: 'None' }] })
  expect(asPublished(content, 'fmcsa_396')).toBe(content)
  expect(asPublished(content, 'none')).toEqual(toContent({ zones: [zone('a', 'Cab', component('1', 'Horn'))] }))
})
