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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it } from 'vitest'

import { useTopNavLinks } from '../use-top-nav-links'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
})

it.each([
  undefined,
  {
    home: true,
    console: false,
    docs: true,
    about: true,
    rankings: true,
    pricing: { enabled: true, requireAuth: true },
  },
])(
  'navigation exposes only Console and Models despite absent or outdated content-page settings (%j)',
  (modules) => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(client)
    client.setQueryData(['status'], { HeaderNavModules: modules })
    function Wrapper(props: { children: ReactNode }) {
      return (
        <QueryClientProvider client={client}>
          {props.children}
        </QueryClientProvider>
      )
    }
    const { result } = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })
    expect(result.current.map((link) => [link.title, link.href])).toEqual([
      ['Console', '/dashboard'],
      ['Models', '/pricing'],
    ])
    if (modules) expect(result.current[1].requiresAuth).toBe(true)
  }
)
