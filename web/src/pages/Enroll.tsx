// SPDX-License-Identifier: AGPL-3.0-or-later
import { QRCodeSVG } from 'qrcode.react'
import { errorText } from '../api/errors.ts'
import { useMeta } from '../session.ts'
import Page from '../shell/Page.tsx'
import { t } from '../text/index.ts'

/** Shows the code that tells the driver app which server to use; see docs/CONTRACTS.md. */
export default function Enroll() {
  const { data: meta, error, refetch } = useMeta()
  return (
    <Page title={t('enroll.title')}>
      {meta ? (
        <div className="card enroll">
          <ol>
            <li>{t('enroll.step_open')}</li>
            <li>{t('enroll.step_scan')}</li>
            <li>{t('enroll.step_sign_in')}</li>
          </ol>
          <QRCodeSVG value={meta.public_url} title={t('enroll.code')} size={256} marginSize={4} level="M" />
          <p className="address">{meta.public_url}</p>
          <p className="hint">{t('enroll.note')}</p>
        </div>
      ) : error ? (
        <>
          <p role="alert">{errorText(error)}</p>
          <button type="button" onClick={() => void refetch()}>{t('try_again')}</button>
        </>
      ) : <output>{t('loading')}</output>}
    </Page>
  )
}
