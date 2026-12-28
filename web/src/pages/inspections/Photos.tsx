// SPDX-License-Identifier: AGPL-3.0-or-later
import { useState } from 'react'
import { getGetPhotoUrl } from '../../api/client.gen.ts'
import { t } from '../../text/index.ts'

/** The photos that a record names. The phone sends them separately, so some may come later or never. */
export default function Photos({ ids, what }: { ids: string[]; what: string }) {
  if (ids.length === 0) return null
  return (
    <ul className="photos">
      {ids.map((id, i) => <li key={id}><Photo id={id} name={t('inspection.photo_of', { what, number: i + 1, count: ids.length })} /></li>)}
    </ul>
  )
}

export function Photo({ id, name }: { id: string; name: string }) {
  const [missing, setMissing] = useState(false)
  if (missing) return <p className="hint">{t('inspection.photo_missing', { photo: name })}</p>
  const url = getGetPhotoUrl(id)
  return <a href={url} target="_blank" rel="noreferrer"><img src={url} alt={name} loading="lazy" onError={() => setMissing(true)} /></a>
}
