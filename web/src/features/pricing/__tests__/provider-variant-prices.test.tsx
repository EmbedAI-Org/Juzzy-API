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
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ModelCard } from '../components/model-card'
import { ModelDetailsContent } from '../components/model-details'
import { ModelPriceCell } from '../components/model-price-cell'
import type { PricingModel } from '../types'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))

const model: PricingModel = {
  id: 1,
  model_name: 'platform-model',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 2,
  enable_groups: ['default'],
  group_ratio: { default: 1 },
  provider_variants: [
    {
      provider_tenant_id: 2,
      provider_name: 'Center Alpha',
      model_ratio: 2,
      completion_ratio: 3,
      billing_mode: 'ratio',
    },
    {
      provider_tenant_id: 3,
      provider_name: 'Center Beta',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", p * 3 + c * 6)',
    },
    {
      provider_tenant_id: 4,
      provider_name: 'Center Gamma',
      model_price: 0.5,
      billing_mode: 'ratio',
    },
  ],
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { data: { groups: [] } } })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('shows the platform default price together with visible center variant prices', () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelDetailsContent
        model={model}
        groupRatio={{ default: 1 }}
        usableGroup={{ default: { desc: '', ratio: 1 } }}
        endpointMap={{}}
        autoGroups={[]}
        tokenUnit='M'
      />
    </QueryClientProvider>
  )
  const section = screen.getByText('Center prices').closest('section')
  expect(section).not.toBeNull()
  const panel = within(section as HTMLElement)
  expect(panel.getByText('Center Alpha')).toBeVisible()
  expect(panel.getByText(/¥4 \/ 1M/)).toBeVisible()
  expect(panel.getByText(/¥12 \/ 1M/)).toBeVisible()
  expect(panel.getByText('Center Beta')).toBeVisible()
  expect(panel.getByText(/¥3 \/ 1M/)).toBeVisible()
  expect(panel.getByText(/¥6 \/ 1M/)).toBeVisible()
  expect(panel.getByText('Center Gamma')).toBeVisible()
  expect(panel.getByText(/¥0.5 \/ request/)).toBeVisible()
  // Platform default remains visible beside the center variants.
  expect(screen.getAllByText(/¥2/).length).toBeGreaterThan(0)
})

it('shows center variant prices in model cards and table price cells', () => {
  const card = render(<ModelCard model={model} onClick={vi.fn()} />)
  const cardPricing = within(
    card.getByRole('group', { name: 'Pricing' })
  )
  expect(cardPricing.getByText('Center Alpha')).toBeVisible()
  expect(cardPricing.getByText(/¥4 \/ 1M/)).toBeVisible()
  expect(cardPricing.getByText('Center Beta')).toBeVisible()
  expect(cardPricing.getByText(/¥3 \/ 1M/)).toBeVisible()
  expect(cardPricing.getByText('Center Gamma')).toBeVisible()
  expect(cardPricing.getByText(/¥0.5 \/ request/)).toBeVisible()

  cleanup()
  const cell = render(<ModelPriceCell model={model} />)
  expect(cell.getByText('Center Alpha')).toBeVisible()
  expect(cell.getByText('Center Beta')).toBeVisible()
  expect(cell.getByText('Center Gamma')).toBeVisible()
})

it('does not show center prices when the model has no provider variants', () => {
  const plain: PricingModel = { ...model, provider_variants: undefined }
  render(<ModelCard model={plain} onClick={vi.fn()} />)
  expect(screen.queryByText('Center prices')).not.toBeInTheDocument()
  expect(screen.queryByText('Center Alpha')).not.toBeInTheDocument()
})
