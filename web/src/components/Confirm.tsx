// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../text/index.ts'
import Dialog from './Dialog.tsx'
import { Form } from './Form.tsx'

interface Props {
  title: string
  text: string
  /** The text of the button that goes ahead. */
  action: string
  /** What the button does, from useSave. If it fails, the dialog stays open and says why. */
  save: { mutate: (input: void, options: { onSuccess: () => void }) => void; isPending: boolean; error: Error | null }
  onClose: () => void
}

/** Asks before something that affects other people or is easy to do by mistake. */
export default function Confirm({ title, text, action, save, onClose }: Props) {
  return (
    <Dialog title={title} onClose={onClose}>
      <Form
        submit={action} busy={save.isPending} error={save.error}
        onSubmit={() => save.mutate(undefined, { onSuccess: onClose })}
        actions={<button type="button" onClick={onClose}>{t('form.cancel')}</button>}
      >
        <p>{text}</p>
      </Form>
    </Dialog>
  )
}
