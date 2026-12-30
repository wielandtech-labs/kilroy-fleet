// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { listEnrolledPhones, removeEnrolledPhone, type EnrolledPhone } from '../../api/client.gen.ts'
import { call } from '../../api/errors.ts'
import Confirm from '../../components/Confirm.tsx'
import EmptyState from '../../components/EmptyState.tsx'
import { useNotify } from '../../components/Notifications.tsx'
import { Table, useList } from '../../components/Table.tsx'
import { usePeople } from '../../lists.ts'
import { useSave } from '../../save.ts'
import { dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

const phonesKey = ['enrolled-phones']

/** The phones on which drivers can sign in with a PIN. Only admins can read them. */
export default function EnrolledPhones() {
  const [removing, setRemoving] = useState<EnrolledPhone | null>(null)
  const list = useList(phonesKey, (cursor) => call(listEnrolledPhones({ cursor })))
  const people = usePeople()
  return (
    <section>
      <h2>{t('enrolled_phones.title')}</h2>
      <p className="hint table-hint">{t('enrolled_phones.text')}</p>
      <Table
        caption={t('enrolled_phones.title')} list={list}
        empty={<EmptyState title={t('enrolled_phones.empty')}>{t('enrolled_phones.empty_text')}</EmptyState>}
        columns={[
          { header: t('enrolled_phones.name'), cell: (phone) => phone.name },
          { header: t('enrolled_phones.enrolled_by'), cell: (phone) => people.data?.find(({ id }) => id === phone.enrolled_by)?.name },
          { header: t('enrolled_phones.enrolled_at'), cell: (phone) => dateTime(phone.enrolled_at) },
          {
            header: t('table.actions'),
            cell: (phone) => (
              <button type="button" aria-label={t('enrolled_phones.remove_named', { name: phone.name })} onClick={() => setRemoving(phone)}>
                {t('enrolled_phones.remove')}
              </button>
            ),
          },
        ]}
      />
      {removing && <RemoveDialog phone={removing} onClose={() => setRemoving(null)} />}
    </section>
  )
}

function RemoveDialog({ phone, onClose }: { phone: EnrolledPhone; onClose: () => void }) {
  const notify = useNotify()
  const save = useSave({
    save: () => call(removeEnrolledPhone(phone.id)),
    refresh: phonesKey,
    onSaved: () => notify({ tone: 'success', text: t('enrolled_phones.removed') }),
  })
  return (
    <Confirm
      title={t('enrolled_phones.remove_named', { name: phone.name })} text={t('enrolled_phones.remove_text')}
      action={t('enrolled_phones.remove')} save={save} onClose={onClose}
    />
  )
}
