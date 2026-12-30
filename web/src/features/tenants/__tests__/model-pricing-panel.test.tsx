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
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { TenantModelPricingPanel } from '../model-pricing-panel'
import type { TenantPricingItem } from '../pricing-api'

const getTenantPricing = vi.fn()
const updateTenantPricing = vi.fn()
const getAdminTenantPricing = vi.fn()
const updateAdminTenantPricing = vi.fn()

vi.mock('../pricing-api', () => ({
  getTenantPricing: (...args: unknown[]) => getTenantPricing(...args),
  updateTenantPricing: (...args: unknown[]) => updateTenantPricing(...args),
  getAdminTenantPricing: (...args: unknown[]) => getAdminTenantPricing(...args),
  updateAdminTenantPricing: (...args: unknown[]) =>
    updateAdminTenantPricing(...args),
}))

function bound(
  item: string,
  min: string,
  max: string,
  status: 'active' | 'disabled' = 'active'
) {
  return {
    id: 1,
    model_name: 'gpt-4o',
    price_item: item,
    min_price: min,
    max_price: max,
    status,
    row_version: 1,
  }
}

function pricingItem(overrides: Partial<TenantPricingItem> = {}): TenantPricingItem {
  return {
    model_name: 'gpt-4o',
    billing_model_name: 'gpt-4o',
    effective: {
      ModelRatio: 1,
      CompletionRatio: 2,
      CacheRatio: 0.5,
      CreateCacheRatio: 1,
      ImageRatio: 1,
      AudioRatio: 1,
      AudioCompletionRatio: 1,
    },
    billing_mode: 'ratio',
    billing_expr: '',
    pricing_version: 'v1',
    token_price_policy_version: 'policy-1234567890',
    quota_per_unit: 500000,
    bounds: [
      bound('p', '1', '5'),
      bound('c', '2', '10'),
      bound('cr', '0', '5'),
      bound('cc', '0', '5'),
      bound('cc1h', '0', '10'),
      bound('cc12h', '0', '10'),
      bound('img', '0', '5'),
      bound('ai', '0', '5'),
      bound('ao', '0', '10'),
    ],
    policies: [],
    version: 1,
    price_config: '{"ModelRatio":1,"CompletionRatio":2}',
    ...overrides,
  }
}

function renderPanel(ui?: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      {ui ?? <TenantModelPricingPanel />}
    </QueryClientProvider>
  )
}

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('TenantModelPricingPanel', () => {
  it('shows read-only bounds and saves a price inside the bounds', async () => {
    const user = userEvent.setup()
    getTenantPricing.mockResolvedValue({
      items: [pricingItem()],
      quota_per_unit: 500000,
    })
    updateTenantPricing.mockResolvedValue({ items: [] })

    renderPanel()
    expect(await screen.findByText('gpt-4o')).toBeVisible()
    expect(screen.getByText('Prompt token (p)')).toBeVisible()
    expect(screen.getByText('Current effective price (CNY / 1M tokens)')).toBeVisible()

    const prompt = screen.getByLabelText('Prompt price (CNY / 1M tokens)')
    const completion = screen.getByLabelText(
      'Completion price (CNY / 1M tokens)'
    )
    await user.clear(prompt)
    await user.type(prompt, '2')
    await user.clear(completion)
    await user.type(completion, '6')
    await user.click(screen.getByRole('button', { name: 'Save tenant price' }))

    await waitFor(() =>
      expect(updateTenantPricing).toHaveBeenCalledWith({
        model_name: 'gpt-4o',
        price_config: { ModelRatio: 1, CompletionRatio: 3 },
        constraint_version: undefined,
      })
    )
  })

  it('blocks out-of-bounds prices before calling the backend', async () => {
    const user = userEvent.setup()
    getTenantPricing.mockResolvedValue({
      items: [pricingItem()],
      quota_per_unit: 500000,
    })

    renderPanel()
    const prompt = await screen.findByLabelText(
      'Prompt price (CNY / 1M tokens)'
    )
    await user.clear(prompt)
    await user.type(prompt, '9')
    await user.click(screen.getByRole('button', { name: 'Save tenant price' }))

    expect(
      await screen.findByText(/must be between .* CNY \/ 1M tokens/)
    ).toBeVisible()
    expect(updateTenantPricing).not.toHaveBeenCalled()
  })

  it('normalizes derived token prices before refilling and saving', async () => {
    const user = userEvent.setup()
    getTenantPricing.mockResolvedValue({
      items: [
        pricingItem({
          effective: {
            ModelRatio: 7,
            CompletionRatio: 12 / 14,
          },
          price_config: '{"ModelRatio":7,"CompletionRatio":0.857142857143}',
          bounds: [
            bound('p', '1', '20'),
            bound('c', '1', '20'),
            bound('cr', '0', '20'),
            bound('cc', '0', '20'),
            bound('cc1h', '0', '20'),
            bound('cc12h', '0', '20'),
            bound('img', '0', '20'),
            bound('ai', '0', '20'),
            bound('ao', '0', '20'),
          ],
        }),
      ],
      quota_per_unit: 500000,
    })
    updateTenantPricing.mockResolvedValue({ items: [] })

    renderPanel()
    const prompt = await screen.findByLabelText(
      'Prompt price (CNY / 1M tokens)'
    )
    const completion = screen.getByLabelText(
      'Completion price (CNY / 1M tokens)'
    )
    expect(prompt).toHaveValue('14')
    expect(completion).toHaveValue('12')

    await user.clear(prompt)
    await user.type(prompt, '15')
    await user.click(screen.getByRole('button', { name: 'Save tenant price' }))

    await waitFor(() =>
      expect(updateTenantPricing).toHaveBeenCalledWith(
        expect.objectContaining({
          model_name: 'gpt-4o',
          price_config: { ModelRatio: 7.5, CompletionRatio: 0.8 },
        })
      )
    )
  })

  it('blocks saving when no active bounds are configured', async () => {
    const user = userEvent.setup()
    getTenantPricing.mockResolvedValue({
      items: [pricingItem({ bounds: [], policies: [] })],
      quota_per_unit: 500000,
    })

    renderPanel()
    await user.click(
      await screen.findByRole('button', { name: 'Save tenant price' })
    )
    expect(
      await screen.findByText(
        'No active token price bounds are configured for this model. Ask Root to configure bounds first.'
      )
    ).toBeVisible()
    expect(updateTenantPricing).not.toHaveBeenCalled()
  })

  it('surfaces backend validation errors', async () => {
    const user = userEvent.setup()
    getTenantPricing.mockResolvedValue({
      items: [pricingItem()],
      quota_per_unit: 500000,
    })
    updateTenantPricing.mockRejectedValue({
      response: {
        data: {
          success: false,
          message: 'model token price is out of bounds',
        },
      },
    })

    renderPanel()
    await user.click(
      await screen.findByRole('button', { name: 'Save tenant price' })
    )
    expect(
      await screen.findByText('model token price is out of bounds')
    ).toBeVisible()
  })

  it('uses admin endpoints for Root tenant pricing', async () => {
    const user = userEvent.setup()
    getAdminTenantPricing.mockResolvedValue({
      items: [pricingItem()],
      quota_per_unit: 500000,
    })
    updateAdminTenantPricing.mockResolvedValue({ items: [] })

    renderPanel(<TenantModelPricingPanel admin tenantId={7} />)
    expect(await screen.findByText('gpt-4o')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Save tenant price' }))
    await waitFor(() =>
      expect(updateAdminTenantPricing).toHaveBeenCalledWith(
        7,
        expect.objectContaining({ model_name: 'gpt-4o' })
      )
    )
    expect(getTenantPricing).not.toHaveBeenCalled()
  })
})
