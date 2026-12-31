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
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { parseHeaderNavModules } from '@/lib/nav-modules'
import { parseSidebarModulesAdmin } from '@/features/system-settings/maintenance/config'

import { TenantConsole } from '../tenant-console'

const getTenantSettings = vi.fn()
const updateTenantSettings = vi.fn()
const getTenantReports = vi.fn()
const getTenantRevenueReport = vi.fn()
const getTenantPrepaidOrders = vi.fn()
const createTenantPrepaidOrder = vi.fn()
const getTenantRedemptions = vi.fn()
const refundTenantPrepaidOrder = vi.fn()
const invalidateTenantRedemption = vi.fn()

vi.mock('@/features/wallet/hooks', () => ({
  useTopupInfo: () => ({
    topupInfo: {
      pay_methods: [{ name: 'Alipay', type: 'alipay' }],
    },
  }),
}))

vi.mock('../pricing-api', () => ({
  getTenantPricing: vi.fn().mockResolvedValue({ items: [], quota_per_unit: 500000 }),
  updateTenantPricing: vi.fn(),
  getAdminTenantPricing: vi.fn(),
  updateAdminTenantPricing: vi.fn(),
}))

vi.mock('../api', () => ({
  createTenantChannel: vi.fn(),
  deleteAdminTenantModelSource: vi.fn(),
  getAdminTenantModels: vi.fn(),
  getTenantBrand: vi.fn(),
  getTenantChannels: vi.fn(),
  getTenantModels: vi.fn(),
  updateAdminTenantModel: vi.fn(),
  updateTenantChannel: vi.fn(),
  updateTenantChannelStatus: vi.fn(),
  updateTenantModel: vi.fn(),
  upsertAdminTenantModelSource: vi.fn(),
  createTenantPrepaidOrder: (...args: unknown[]) =>
    createTenantPrepaidOrder(...args),
  getTenantPrepaidOrders: (...args: unknown[]) =>
    getTenantPrepaidOrders(...args),
  getTenantRedemptions: (...args: unknown[]) => getTenantRedemptions(...args),
  getTenantReports: (...args: unknown[]) => getTenantReports(...args),
  getTenantRevenueReport: (...args: unknown[]) =>
    getTenantRevenueReport(...args),
  downloadTenantRevenueReport: vi.fn(),
  refundTenantPrepaidOrder: (...args: unknown[]) =>
    refundTenantPrepaidOrder(...args),
  getTenantSettings: (...args: unknown[]) => getTenantSettings(...args),
  getTenantUsers: vi.fn(),
  invalidateTenantRedemption: (...args: unknown[]) =>
    invalidateTenantRedemption(...args),
  updateTenantBrand: vi.fn(),
  updateTenantSettings: (...args: unknown[]) => updateTenantSettings(...args),
}))

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderSettings() {
  return render(
    <QueryClientProvider client={client}>
      <TenantConsole section='settings' />
    </QueryClientProvider>
  )
}

describe('TenantConsole settings editor', () => {
  it('saves navigation JSON as objects that status parsing can use', async () => {
    const user = userEvent.setup()
    const definitions = [
      {
        key: 'navigation.header_nav_modules',
        category: 'navigation',
        scope: 'tenant_override',
        value_type: 'json',
      },
      {
        key: 'navigation.sidebar_modules_admin',
        category: 'navigation',
        scope: 'tenant_override',
        value_type: 'json',
      },
      {
        key: 'console.announcements',
        category: 'console',
        scope: 'tenant_override',
        value_type: 'json',
      },
    ]
    getTenantSettings.mockResolvedValue({
      whitelist: definitions,
      values: {
        'navigation.header_nav_modules': {
          home: true,
          pricing: { enabled: true, requireAuth: false },
        },
        'navigation.sidebar_modules_admin': {
          admin: { enabled: true, models: true },
          personal: { enabled: true, topup: true },
        },
        'console.announcements': [],
      },
      overrides: {},
    })
    updateTenantSettings.mockImplementation(async (payload: unknown) => ({
      values: payload,
      overrides: payload,
    }))

    const invalidateSpy = vi.spyOn(client, 'invalidateQueries')
    renderSettings()
    const headerInput = await screen.findByLabelText(
      'Header Navigation Modules'
    )
    fireEvent.change(headerInput, {
      target: {
        value:
          '{"home":true,"pricing":{"enabled":false,"requireAuth":true}}',
      },
    })
    const sidebarInput = screen.getByLabelText('Admin Sidebar Modules')
    fireEvent.change(sidebarInput, {
      target: {
        value:
          '{"admin":{"enabled":true,"models":true},"personal":{"enabled":true,"topup":false}}',
      },
    })
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateTenantSettings).toHaveBeenCalledTimes(1))
    await waitFor(() =>
      expect(invalidateSpy).toHaveBeenCalledWith({
        queryKey: ['status'],
      })
    )
    const saved = updateTenantSettings.mock.calls[0][0] as Record<
      string,
      unknown
    >
    expect(saved['navigation.header_nav_modules']).toEqual({
      home: true,
      pricing: { enabled: false, requireAuth: true },
    })
    expect(saved['navigation.sidebar_modules_admin']).toEqual({
      admin: { enabled: true, models: true },
      personal: { enabled: true, topup: false },
    })

    // The saved value is JSON-encoded by the status endpoint and parsed by the menus.
    const header = parseHeaderNavModules(
      JSON.stringify(saved['navigation.header_nav_modules'])
    )
    expect(header.home).toBe(true)
    expect(header.pricing).toEqual({ enabled: false, requireAuth: true })
    const sidebar = parseSidebarModulesAdmin(
      JSON.stringify(saved['navigation.sidebar_modules_admin'])
    )
    expect(sidebar.personal.topup).toBe(false)
  })
})

describe('TenantConsole reports', () => {
  it('labels report quotas with explicit quota units', async () => {
    getTenantReports.mockResolvedValue({
      user_count: 2,
      quota_sum: 1234,
      used_quota_sum: 567,
    })
    getTenantRevenueReport.mockResolvedValue({
      scope: { is_root: false, tenant_id: 2, tenant_type: 'distributor' },
      filters: { view: 'events', page: 1, page_size: 20 },
      summary: {
        event_count: 0,
        total_amount_quota: 0,
        total_consumption_micro_minor: '0',
        total_commissionable_amount_quota: 0,
        total_commissionable_micro_minor: '0',
        share_count: 0,
        total_share_payable_micro_minor: '0',
        provider_entry_count: 0,
        debt_recovery_micro_minor: '0',
        compensation_cost_micro_minor: '0',
        total_provider_entry_micro_minor: '0',
      },
      items: [],
      total: 0,
      page: 1,
      page_size: 20,
    })

    render(
      <QueryClientProvider client={client}>
        <TenantConsole section='reports' />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Remaining Quota (quota)')
    ).toBeInTheDocument()
    expect(screen.getByText('Used Quota (quota)')).toBeInTheDocument()
    expect(screen.getByText('1234')).toBeInTheDocument()
    expect(screen.getByText('567')).toBeInTheDocument()
  })
})
