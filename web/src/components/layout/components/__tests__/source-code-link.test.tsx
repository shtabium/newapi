/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'

import { SourceCodeLink } from '../source-code-link'

test('the header link opens the fork repository in a new tab', () => {
  render(<SourceCodeLink />)

  const link = screen.getByRole('link', { name: 'Source code on GitHub' })
  expect(link).toHaveAttribute('href', 'https://github.com/shtabium/newapi')
  expect(link).toHaveAttribute('target', '_blank')
})

test('keyboard focus reveals the license and describes the link', async () => {
  const user = userEvent.setup()
  render(<SourceCodeLink />)
  const link = screen.getByRole('link', { name: 'Source code on GitHub' })

  await user.tab()

  const tooltip = await screen.findByRole('tooltip')
  expect(link).toHaveFocus()
  expect(tooltip).toHaveTextContent('AGPL v3')
  expect(link).toHaveAccessibleDescription(tooltip.textContent ?? '')
})
