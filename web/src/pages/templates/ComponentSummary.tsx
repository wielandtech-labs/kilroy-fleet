// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../../text/index.ts'
import { itemNames } from './compare.ts'
import type { Component } from './content.ts'

/** Everything that is set for a component, in short. */
export default function ComponentSummary({ component }: { component: Component }) {
  const facts = [
    t(`severity.${component.default_severity}`),
    component.defect_needs_photo && t('templates.photo_short'),
    component.allowed_answers.includes('not_applicable') && t('templates.not_applicable_short'),
    component.fmcsa_items.length > 0 && t('templates.covers', { items: itemNames(component.fmcsa_items) }),
  ].filter(Boolean)
  return (
    <div className="component-text">
      <p className="component-name">{component.name}</p>
      <p className="hint">{facts.join(' · ')}</p>
    </div>
  )
}
