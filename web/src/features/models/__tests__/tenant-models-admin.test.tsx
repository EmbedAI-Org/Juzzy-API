import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TenantModelsAdmin } from '../components/tenant-models-admin'

const listTenants = vi.fn()
const getAdminTenantModels = vi.fn()

const getAdminTenantPricing = vi.fn()
vi.mock('@/features/tenants/pricing-api', () => ({
  getAdminTenantPricing: (...args: unknown[]) =>
    getAdminTenantPricing(...args),
  updateAdminTenantPricing: vi.fn(),
  getTenantPricing: vi.fn(),
  updateTenantPricing: vi.fn(),
}))

vi.mock('@/features/tenants/api', () => ({
  listTenants: (...args: unknown[]) => listTenants(...args),
  getAdminTenantModels: (...args: unknown[]) => getAdminTenantModels(...args),
  updateAdminTenantModel: vi.fn(),
  upsertAdminTenantModelSource: vi.fn(),
  deleteAdminTenantModelSource: vi.fn(),
  getTenantModels: vi.fn(),
  updateTenantModel: vi.fn(),
}))

let client: QueryClient
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

describe('TenantModelsAdmin', () => {
  it('selects a tenant and loads its model catalog for root', async () => {
    getAdminTenantPricing.mockResolvedValue({ items: [], quota_per_unit: 500000 })
    listTenants.mockResolvedValue([
      { id: 7, code: 'acme', name: 'Acme', type: 'distributor' },
    ])
    getAdminTenantModels.mockResolvedValue([
      {
        model_name: 'gpt-4o',
        model: 'gpt-4o',
        global_status: 1,
        status: 'delisted',
        root_locked: false,
        status_reason: 'not resold',
        sort_order: 0,
        display_text: '',
        source_policy: '',
        version: 1,
        sources: [],
        access: {
          allowed: false,
          displayable: false,
          reason: 'model_not_listed',
          status: 'delisted',
          root_locked: false,
          status_version: 1,
          pricing_version: 0,
        },
      },
    ])
    render(
      <QueryClientProvider client={client}>
        <TenantModelsAdmin />
      </QueryClientProvider>
    )
    await waitFor(() => expect(getAdminTenantModels).toHaveBeenCalledWith(7))
    await screen.findByText('gpt-4o')
    expect(screen.getByText('Tenant model catalog')).toBeTruthy()
    expect(screen.getAllByText('Delisted').length).toBeGreaterThan(0)
  })
})
