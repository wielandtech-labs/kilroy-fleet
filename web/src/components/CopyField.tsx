// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../text/index.ts'
import { TextField } from './Form.tsx'
import { useNotify } from './Notifications.tsx'

interface Props {
  label: string
  value: string
  /** The text of the button. */
  action: string
  copied: string
}

/** Shows something secret for the only time, with a button that copies it. */
export default function CopyField({ label, value, action, copied }: Props) {
  const notify = useNotify()
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
      notify({ tone: 'success', text: copied })
    } catch {
      notify({ tone: 'error', text: t('copy.not_copied') })
    }
  }
  return (
    <>
      <TextField label={label} hint={t('copy.once')} readOnly value={value} onFocus={(event) => event.target.select()} />
      <div className="buttons"><button type="button" className="primary" onClick={() => void copy()}>{action}</button></div>
    </>
  )
}
