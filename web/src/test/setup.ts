// SPDX-License-Identifier: AGPL-3.0-or-later
import { cleanup } from '@testing-library/react'
import { afterEach, vi } from 'vitest'

window.scrollTo = () => {} // which jsdom lacks

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
