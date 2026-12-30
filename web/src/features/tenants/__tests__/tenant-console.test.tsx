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
  getTenantReports: vi.fn(),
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

describe('TenantConsole prepaid orders', () => {
  it('creates a prepaid order from the owner redemptions page', async () => {
    const user = userEvent.setup()
    getTenantPrepaidOrders.mockResolvedValue({ items: [], total: 0 })
    getTenantRedemptions.mockResolvedValue({ items: [], total: 0 })
    createTenantPrepaidOrder.mockResolvedValue({
      order: { id: 1, name: 'batch', count: 2, status: 'pending' },
    })

    render(
      <QueryClientProvider client={client}>
        <TenantConsole section='redemptions' />
      </QueryClientProvider>
    )

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'batch' } })
    fireEvent.change(screen.getByLabelText('Quantity'), {
      target: { value: '2' },
    })
    fireEvent.change(screen.getByLabelText('Unit price (CNY)'), {
      target: { value: '12.34' },
    })
    await user.click(
      screen.getByRole('button', { name: 'Create prepaid order' })
    )

    await waitFor(() =>
      expect(createTenantPrepaidOrder).toHaveBeenCalledWith({
        name: 'batch',
        count: 2,
        unit_amount_minor: 1234,
        expired_time: 0,
        payment_method: 'alipay',
      })
    )
  })
})

describe('TenantConsole redemption codes', () => {
  const paidOrder = {
    id: 7,
    tenant_id: 2,
    owner_user_id: 1,
    trade_no: 'prepaid-7',
    name: 'QA prepaid',
    count: 2,
    unit_amount_minor: 100,
    net_collected_minor: 200,
    refunded_minor: 0,
    total_quota: 1000000,
    issued_quota: 1000000,
    redeemed_count: 0,
    expired_time: 0,
    payment_method: 'alipay',
    payment_provider: 'epay',
    status: 'paid',
    paid_at: 0,
    created_at: 0,
    updated_at: 0,
  }
  const makeCode = (id: number, key: string, status = 1) => ({
    id,
    key,
    source_order_id: 7,
    name: 'QA prepaid',
    status,
    quota: 500000,
    count: 1,
    created_time: 0,
    redeemed_time: 0,
    expired_time: 0,
    used_user_id: 0,
  })

  it('exposes paid redeem codes with copy and shows translated status', async () => {
    const user = userEvent.setup()
    getTenantPrepaidOrders.mockResolvedValue({ items: [paidOrder], total: 1 })
    getTenantRedemptions.mockResolvedValue({
      items: [makeCode(101, 'code-one'), makeCode(102, 'code-two')],
      total: 2,
    })
    const clipboard = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue()

    render(
      <QueryClientProvider client={client}>
        <TenantConsole section='redemptions' />
      </QueryClientProvider>
    )

    const viewCodes = await screen.findByRole('button', {
      name: 'View codes',
    })
    await user.click(viewCodes)
    expect(screen.getAllByText('code-one').length).toBeGreaterThanOrEqual(2)
    expect(screen.queryByText('Status: 1')).toBeNull()
    expect(screen.getAllByText('Status: Enabled').length).toBeGreaterThanOrEqual(2)
    const copyButtons = screen.getAllByRole('button', { name: 'Copy' })
    await user.click(copyButtons[0])
    expect(clipboard).toHaveBeenCalledWith('code-one')
  })

  it('refreshes redemption codes after refunding a prepaid order', async () => {
    const user = userEvent.setup()
    getTenantPrepaidOrders.mockResolvedValue({ items: [paidOrder], total: 1 })
    getTenantRedemptions.mockResolvedValue({
      items: [makeCode(101, 'code-one')],
      total: 1,
    })
    refundTenantPrepaidOrder.mockResolvedValue({
      order: { ...paidOrder, status: 'refunded' },
      refunded_minor: 200,
    })
    const invalidateSpy = vi.spyOn(client, 'invalidateQueries')

    render(
      <QueryClientProvider client={client}>
        <TenantConsole section='redemptions' />
      </QueryClientProvider>
    )

    await user.click(await screen.findByRole('button', { name: 'Refund' }))
    await waitFor(() => expect(refundTenantPrepaidOrder).toHaveBeenCalledWith(7))
    await waitFor(() =>
      expect(invalidateSpy).toHaveBeenCalledWith({
        queryKey: ['tenant', 'redemptions'],
      })
    )
  })

  it('hides invalidate and copy for disabled redemption codes', async () => {
    getTenantPrepaidOrders.mockResolvedValue({ items: [], total: 0 })
    getTenantRedemptions.mockResolvedValue({
      items: [makeCode(103, 'code-disabled', 2)],
      total: 1,
    })

    render(
      <QueryClientProvider client={client}>
        <TenantConsole section='redemptions' />
      </QueryClientProvider>
    )

    expect(await screen.findByText('code-disabled')).toBeVisible()
    expect(screen.getByText('Status: Disabled')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Invalidate' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull()
  })
})
