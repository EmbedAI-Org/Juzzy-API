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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeAll, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { PlaygroundPriceHint } from '../components/input/playground-price-hint'

const i18n = createInstance()

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    nsSeparator: false,
    resources: { en: { translation: {} } },
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

function renderHint(centerValue: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <PlaygroundPriceHint
          model='demo-model'
          group='default'
          centers={[{ id: 2, code: 'center-a', name: 'Center A' }]}
          centerValue={centerValue}
        />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

it('shows CNY unit price and balance hint, using the selected center variant', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      displayInCurrency: true,
      quotaDisplayType: 'CNY',
      quotaPerUnit: 500000,
      usdExchangeRate: 1,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    },
  })
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'A',
    role: 1,
    quota: 500000,
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          model_name: 'demo-model',
          quota_type: 0,
          model_ratio: 1,
          completion_ratio: 2,
          model_price: 0,
          enable_groups: ['default'],
          provider_variants: [
            {
              provider_tenant_id: 2,
              model_ratio: 3,
              completion_ratio: 1,
            },
          ],
        },
      ],
      vendors: [],
      group_ratio: { default: 1 },
      usable_group: { default: { desc: 'Default', ratio: 1 } },
      supported_endpoint: {},
      auto_groups: [],
    },
  } as never)

  const { unmount } = renderHint('')
  await waitFor(() =>
    expect(screen.getByTestId('playground-price-hint')).toHaveTextContent(
      'Input price: ¥2 / 1M token'
    )
  )
  expect(screen.getByTestId('playground-price-hint')).toHaveTextContent(
    'Output price: ¥4 / 1M token'
  )
  expect(screen.getByTestId('playground-price-hint')).toHaveTextContent(
    'Balance: ¥1'
  )
  unmount()

  renderHint('center-a')
  await waitFor(() =>
    expect(screen.getByTestId('playground-price-hint')).toHaveTextContent(
      'Input price: ¥6 / 1M token'
    )
  )
  expect(screen.getByTestId('playground-price-hint')).toHaveTextContent(
    'Output price: ¥6 / 1M token'
  )
})
