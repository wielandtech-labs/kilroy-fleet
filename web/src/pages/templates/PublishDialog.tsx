// SPDX-License-Identifier: AGPL-3.0-or-later
import type { UseMutationResult } from '@tanstack/react-query'
import { useState } from 'react'
import { VehicleLifecycle, type FmcsaItem, type TemplateCoverageProblem, type TemplateVersion, type VehicleType } from '../../api/client.gen.ts'
import { ApiError, hasCode } from '../../api/errors.ts'
import Dialog from '../../components/Dialog.tsx'
import { CheckboxField, Form } from '../../components/Form.tsx'
import Pending from '../../components/Pending.tsx'
import { useVehicles } from '../../lists.ts'
import { t } from '../../text/index.ts'
import { itemNames } from './compare.ts'
import { isComplete, uncoveredItems, type Content } from './content.ts'

interface Props {
  content: Content
  checked: boolean
  type: VehicleType
  /** The number that the new version will have. */
  number: number
  publish: Pick<UseMutationResult<TemplateVersion, Error, FmcsaItem[]>, 'mutate' | 'isPending' | 'error'>
  onClose: () => void
  /** Not called if the user has left the page by then. */
  onPublished: (version: TemplateVersion) => void
}

/** Says what publishing affects and what is missing, before the version becomes final. */
export default function PublishDialog({ content, checked, type, number, publish, onClose, onPublished }: Props) {
  const vehicles = useVehicles()
  const [confirmed, setConfirmed] = useState(false)
  const [asked, setAsked] = useState(false)
  const count = vehicles.data?.filter((vehicle) => vehicle.type_id === type.id && vehicle.status === VehicleLifecycle.active).length

  let uncovered = checked ? uncoveredItems(content) : []
  // The rule set can have changed since the draft was opened. The server decides.
  if (publish.error instanceof ApiError && hasCode(publish.error, 'items_uncovered')) {
    uncovered = (publish.error.problem as Partial<TemplateCoverageProblem>).uncovered_items ?? uncovered
  }

  if (!isComplete(content)) {
    const empty = content.zones.filter((zone) => zone.components.length === 0).map(({ name }) => name).join(', ')
    return (
      <Dialog title={t('publish.incomplete')} onClose={onClose}>
        <p>{empty ? t('publish.empty_zones', { zones: empty }) : t('publish.no_zones')}</p>
      </Dialog>
    )
  }
  return (
    <Dialog title={t('publish.title', { number })} onClose={onClose}>
      {count === undefined || vehicles.isFetching || vehicles.error ? (
        <Pending error={vehicles.isFetching ? null : vehicles.error} retry={vehicles.refetch} />
      ) : (
        <Form
          submit={t('publish.submit')} busy={publish.isPending} error={publish.error}
          onSubmit={() => {
            setAsked(true)
            if (uncovered.length === 0 || confirmed) publish.mutate(uncovered, { onSuccess: onPublished })
          }}
          actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
        >
          <p><strong>{t('publish.affects', { count, type: type.name })}</strong></p>
          <p>{t('publish.text')}</p>
          {uncovered.length > 0 && (
            <>
              <p className="note warning">{t('publish.uncovered', { items: itemNames(uncovered) })}</p>
              <CheckboxField
                label={t('publish.confirm')} checked={confirmed} onChange={(event) => setConfirmed(event.target.checked)}
                error={asked && !confirmed ? t('publish.confirm_needed') : undefined}
              />
            </>
          )}
        </Form>
      )}
    </Dialog>
  )
}
