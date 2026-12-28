// SPDX-License-Identifier: AGPL-3.0-or-later
import { errorText } from '../api/errors.ts'
import { t } from '../text/index.ts'

/** Stands in for something that is still being read, or that could not be. */
export default function Pending({ error, retry }: { error?: Error | null; retry: () => unknown }) {
  if (!error) return <output>{t('loading')}</output>
  return (
    <>
      <p role="alert">{errorText(error)}</p>
      <button type="button" onClick={() => void retry()}>{t('try_again')}</button>
    </>
  )
}
