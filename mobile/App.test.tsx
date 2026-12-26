// SPDX-License-Identifier: Apache-2.0
import { render, screen } from '@testing-library/react-native'
import App from './App'

test('shows the product name', async () => {
  await render(<App />)
  expect(screen.getByRole('header', { name: 'Kilroy Fleet' })).toBeTruthy()
})
