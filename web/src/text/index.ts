// SPDX-License-Identifier: AGPL-3.0-or-later

// Every text that people read is in en.json. Look one up with t('sign_in.title').
import i18next from 'i18next'
import en from './en.json'

declare module 'i18next' {
  interface CustomTypeOptions {
    resources: { translation: typeof en }
  }
}

void i18next.init({
  lng: 'en',
  resources: { en: { translation: en } },
  initAsync: false,
  interpolation: { escapeValue: false }, // React escapes text itself
})

export const t = i18next.t
