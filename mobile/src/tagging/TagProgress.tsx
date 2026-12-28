// SPDX-License-Identifier: Apache-2.0
import { Paragraph } from '../components/ui'
import { countedText, text } from '../text'
import { hasTag, needsTag, type TaggedVehicle } from './tagging'

/** Counts only the zones where a template asks for a scan. */
export function TagProgress({ vehicle: { zones } }: { vehicle: TaggedVehicle }) {
  if (!zones.some((zone) => zone.in_use)) return <Paragraph>{text('tagging.no_zones')}</Paragraph>
  const needed = zones.filter(needsTag)
  if (needed.length === 0) return <Paragraph>{text('tagging.none_needed')}</Paragraph>
  return <Paragraph>{countedText('tagging.progress', needed.length, { done: String(needed.filter(hasTag).length) })}</Paragraph>
}
