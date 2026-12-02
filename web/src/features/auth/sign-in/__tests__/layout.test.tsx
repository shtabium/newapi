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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'

import { SignIn } from '..'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
})

it('sign-in shows a centered title and provider button without a signup subtitle or divider', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  client.setQueryData(['status'], {
    register_enabled: true,
    password_login_enabled: false,
    github_oauth: true,
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '(auth)' })
  const signIn = createRoute({
    getParentRoute: () => auth,
    path: '/sign-in',
    component: SignIn,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([signIn])]),
    history: createMemoryHistory({ initialEntries: ['/sign-in'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  const title = await screen.findByRole('heading', { name: 'Sign in' })
  expect(title).toHaveClass('text-center')
  expect(title.className).not.toMatch(/(?:sm|md|lg):text-left/)
  expect(screen.queryByText("Don't have an account?")).not.toBeInTheDocument()
  expect(screen.queryByText('Or continue with')).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: /Continue with GitHub$/ })
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('link', { name: 'Open Shtabium Bridge' })
  ).not.toBeInTheDocument()
})
