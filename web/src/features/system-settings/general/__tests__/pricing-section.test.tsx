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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PricingSection } from '../pricing-section'

function Fixture() {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <PricingSection
          defaultValues={{
            QuotaPerUnit: 500000,
            DisplayInCurrencyEnabled: true,
            DisplayTokenStatEnabled: true,
            general_setting: {
              quota_display_type: 'CNY',
            },
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

async function renderPricing() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const router = createRouter({
    routeTree: createRootRoute({ component: Fixture }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return screen.findByRole('combobox', { name: 'Display Mode' })
}

beforeEach(() => {
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

test('offers only CNY and tokens display without retired USD or custom currency controls', async () => {
  const user = userEvent.setup()
  const mode = await renderPricing()

  expect(screen.queryByText('CNY per USD')).not.toBeInTheDocument()
  expect(screen.queryByText('USD Exchange Rate')).not.toBeInTheDocument()
  expect(screen.queryByText('Custom Currency Symbol')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('spinbutton', { name: 'Units per USD' })
  ).not.toBeInTheDocument()

  await user.click(mode)
  expect(await screen.findByRole('option', { name: 'CNY' })).toBeVisible()
  expect(screen.getByRole('option', { name: 'Tokens Only' })).toBeVisible()
  expect(screen.queryByRole('option', { name: 'USD' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('option', { name: 'Custom Currency' })
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('option', { name: 'Tokens Only' }))
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => expect(api.put).toHaveBeenCalled())
  const calls = vi.mocked(api.put).mock.calls
  expect(
    calls.some(
      ([, body]) =>
        typeof body === 'object' &&
        body !== null &&
        'key' in body &&
        body.key === 'general_setting.quota_display_type' &&
        (body as Record<string, unknown>).value === 'TOKENS'
    )
  ).toBe(true)
  expect(
    calls.some(
      ([, body]) =>
        typeof body === 'object' &&
        body !== null &&
        'key' in body &&
        (body.key === 'USDExchangeRate' ||
          body.key === 'general_setting.custom_currency_symbol' ||
          body.key === 'general_setting.custom_currency_exchange_rate')
    )
  ).toBe(false)
})
