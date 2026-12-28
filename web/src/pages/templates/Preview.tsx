// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../../text/index.ts'
import type { Content } from './content.ts'

/** Shows at the width of a phone what a driver reads. The buttons of the app are only drawn. */
export default function Preview({ content }: { content: Content }) {
  return (
    // It scrolls by itself, which must also work by keyboard.
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
    <section className="phone" aria-label={t('preview.label')} tabIndex={0}>
      {content.zones.length === 0 && <p className="hint">{t('preview.empty')}</p>}
      {content.zones.map((zone) => (
        <div key={zone.key} className="phone-zone">
          <h3>{zone.name}</h3>
          <p className="hint">{t(zone.requires_scan ? 'preview.scan' : 'preview.no_scan')}</p>
          {zone.components.map((component) => (
            <div key={component.key} className="phone-component">
              <h4>{component.name}</h4>
              {component.instructions && <p className="instructions">{component.instructions}</p>}
              <p className="answers">
                {(['ok', 'defect', 'not_applicable'] as const).filter((answer) => component.allowed_answers.includes(answer)).map((answer) => (
                  <span key={answer}>{t(`answer.${answer}`)}</span>
                ))}
              </p>
              {component.defect_needs_photo && <p className="hint">{t('preview.photo')}</p>}
            </div>
          ))}
        </div>
      ))}
    </section>
  )
}
