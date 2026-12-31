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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { formatTimestampToDate } from '@/lib/format'

import { RevenueReportPanel } from '../revenue-report-panel'

const getTenantRevenueReport = vi.fn()
const getAdminRevenueReport = vi.fn()
const getTenantModels = vi.fn()
const getModels = vi.fn()
const downloadTenantRevenueReport = vi.fn()
const downloadAdminRevenueReport = vi.fn()

vi.mock('../api', () => ({
  getTenantRevenueReport: (...args: unknown[]) =>
    getTenantRevenueReport(...args),
  getAdminRevenueReport: (...args: unknown[]) => getAdminRevenueReport(...args),
  getTenantModels: (...args: unknown[]) => getTenantModels(...args),
  downloadTenantRevenueReport: (...args: unknown[]) =>
    downloadTenantRevenueReport(...args),
  downloadAdminRevenueReport: (...args: unknown[]) =>
    downloadAdminRevenueReport(...args),
}))

vi.mock('@/features/models/api', () => ({
  getModels: (...args: unknown[]) => getModels(...args),
}))

const OPERATION_TIME = 1798689600
const LEDGER_TIME = 1767100000

const eventReport = {
  scope: { is_root: false, tenant_id: 2, tenant_type: 'distributor' },
  filters: { view: 'events', page: 1, page_size: 20 },
  summary: {
    event_count: 2,
    total_amount_quota: 200,
    total_consumption_micro_minor: '9007199254740993',
    total_commissionable_amount_quota: 200,
    total_commissionable_micro_minor: '-9007199254740993',
    share_count: 3,
    total_share_payable_micro_minor: '0',
    provider_entry_count: 1,
    debt_recovery_micro_minor: '1000',
    compensation_cost_micro_minor: '2000',
    total_provider_entry_micro_minor: '3000',
  },
  items: [
    {
      id: 1,
      operation_id: 'op-1',
      settlement_sequence: 0,
      projection_seq: 1,
      event_type: 'final',
      customer_tenant_id: 2,
      provider_tenant_id: 5,
      user_id: 1,
      token_id: 0,
      channel_id: 0,
      model_name: 'gpt-4o',
      usage_period: '2026-12-30',
      pre_consumed_quota: 150,
      final_quota: 120,
      amount: 120,
      consumption_micro_minor: '9007199254740993',
      commissionable_amount: 120,
      commissionable_micro_minor: '-9007199254740993',
      currency: 'CNY',
      funding_source_detail: '',
      price_rule_snapshot: '',
      original_event_id: null,
      adjustment_reason: '',
      created_at: LEDGER_TIME,
      username: 'dist_user',
      operation_created_at: OPERATION_TIME,
    },
  ],
  total: 1,
  page: 1,
  page_size: 20,
}

const shareReport = {
  ...eventReport,
  filters: { view: 'shares', page: 1, page_size: 20 },
  items: [
    {
      id: 9,
      event_id: 1,
      operation_id: 'op-share',
      settlement_sequence: 0,
      projection_seq: 1,
      event_type: 'final',
      customer_tenant_id: 2,
      provider_tenant_id: 5,
      model_name: 'gpt-4o',
      beneficiary_id: 7,
      beneficiary_type: 'compute_center',
      beneficiary_code: 'center-a',
      beneficiary_tenant_id: 5,
      rule_item_id: 3,
      ratio_bps: 6000,
      payable_micro_minor: '9007199254740993',
      usage_period: '2026-12-30',
      settlement_period: null,
      original_share_id: null,
      rule_snapshot: '',
      user_id: 7,
      username: 'share_user',
      created_at: LEDGER_TIME,
      operation_created_at: OPERATION_TIME,
    },
  ],
}

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  getTenantRevenueReport.mockResolvedValue(eventReport)
  getAdminRevenueReport.mockResolvedValue({
    ...eventReport,
    scope: { is_root: true, tenant_id: 0, tenant_type: 'platform' },
    total: 25,
  })
  getTenantModels.mockResolvedValue([
    { model_name: 'gpt-4o' },
    { model_name: 'claude-x' },
  ])
  getModels.mockResolvedValue({
    success: true,
    data: {
      items: [{ model_name: 'gpt-4o' }, { model_name: 'claude-x' }],
      total: 2,
      page: 1,
      page_size: 200,
    },
  })
  downloadTenantRevenueReport.mockResolvedValue(undefined)
  downloadAdminRevenueReport.mockResolvedValue(undefined)
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderPanel(mode: 'tenant' | 'root') {
  return render(
    <QueryClientProvider client={client}>
      <RevenueReportPanel mode={mode} />
    </QueryClientProvider>
  )
}

describe('RevenueReportPanel', () => {
  it('renders exact micro-minor values and transaction rows for tenant scope', async () => {
    renderPanel('tenant')
    expect(await screen.findByText('op-1')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(screen.getByText('2026-12-30')).toBeInTheDocument()
    expect(screen.getByText('dist_user')).toBeInTheDocument()
    expect(
      screen.getByText(formatTimestampToDate(OPERATION_TIME))
    ).toBeInTheDocument()
    const eventsTable = screen.getByRole('table')
    expect(within(eventsTable).getByText('Quota (quota)')).toBeInTheDocument()
    expect(
      within(eventsTable).getByText('Consumption Fee (CNY)')
    ).toBeInTheDocument()
    expect(
      within(eventsTable).getByText('Commissionable Fee (CNY)')
    ).toBeInTheDocument()
    expect(
      within(eventsTable).queryByText('Amount')
    ).not.toBeInTheDocument()
    expect(getTenantRevenueReport).toHaveBeenCalledWith(
      expect.objectContaining({ view: 'events', page: 1, page_size: 20 })
    )

    const text = document.body.textContent ?? ''
    expect(text).toContain('90,071,992.54740993')
    expect(text).toContain('-¥90,071,992.54740993')
    expect(text).toContain('0.00001')
    expect(text).toContain('0.00002')
    expect(text).not.toContain('9.007199254740993')
  })

  it('switches to shares and keeps settlement period empty in this version', async () => {
    const user = userEvent.setup()
    getTenantRevenueReport.mockImplementation(async (params: unknown) => {
      const view = (params as { view?: string }).view
      return view === 'shares' ? shareReport : eventReport
    })
    renderPanel('tenant')
    await screen.findByText('op-1')
    await user.click(screen.getByRole('combobox', { name: 'Report View' }))
    await user.click(await screen.findByRole('option', { name: 'Shares' }))

    expect(await screen.findByText('op-share')).toBeInTheDocument()
    expect(screen.getByText('share_user')).toBeInTheDocument()
    expect(
      screen.getByText(formatTimestampToDate(OPERATION_TIME))
    ).toBeInTheDocument()
    expect(
      screen.getByText('compute_center · center-a · #5')
    ).toBeInTheDocument()
    expect(screen.getByText('6000 bps')).toBeInTheDocument()
    await waitFor(() =>
      expect(getTenantRevenueReport).toHaveBeenLastCalledWith(
        expect.objectContaining({ view: 'shares' })
      )
    )
    const settlementHeader = screen.getByText('Settlement Period')
    const headerRow = settlementHeader.closest('tr')
    expect(headerRow).not.toBeNull()
    const table = settlementHeader.closest('table')
    expect(table).not.toBeNull()
    expect(
      within(table as HTMLTableElement).getByText('Payable Fee (CNY)')
    ).toBeInTheDocument()
    const firstRow = within(table as HTMLTableElement).getAllByRole('row')[1]
    const cells = within(firstRow).getAllByRole('cell')
    expect(cells.at(-1)?.textContent).toBe('—')
    expect(document.body.textContent).not.toContain('Settled')
    expect(document.body.textContent).not.toContain('Paid')
  })

  it('labels provider entry amounts with the CNY currency', async () => {
    const user = userEvent.setup()
    getTenantRevenueReport.mockImplementation(async (params: unknown) => {
      const view = (params as { view?: string }).view
      if (view !== 'provider_entries') return eventReport
      return {
        ...eventReport,
        filters: { view: 'provider_entries', page: 1, page_size: 20 },
        items: [
          {
            id: 11,
            operation_id: 'op-entry',
            event_type: 'final',
            model_name: 'gpt-4o',
            beneficiary_id: 7,
            beneficiary_type: 'compute_center',
            beneficiary_code: 'center-a',
            beneficiary_tenant_id: 5,
            entry_type: 'compensation_cost',
            ratio_bps: 10000,
            amount_micro_minor: '1000',
            usage_period: '2026-12-30',
            settlement_period: null,
            user_id: 8,
            username: 'entry_user',
            operation_created_at: OPERATION_TIME,
          },
        ],
        total: 1,
      }
    })
    renderPanel('tenant')
    await screen.findByText('op-1')
    await user.click(screen.getByRole('combobox', { name: 'Report View' }))
    await user.click(
      await screen.findByRole('option', { name: 'Provider Entries' })
    )
    expect(await screen.findByText('op-entry')).toBeInTheDocument()
    expect(screen.getByText('entry_user')).toBeInTheDocument()
    const providerTable = screen.getByRole('table')
    expect(within(providerTable).getByText('Fee (CNY)')).toBeInTheDocument()
  })

  it('sends tenant filters on search and exports the current view', async () => {
    const user = userEvent.setup()
    renderPanel('tenant')
    await screen.findByText('op-1')

    await user.click(screen.getByRole('button', { name: 'Date Range' }))
    fireEvent.change(screen.getByLabelText('Start Time'), {
      target: { value: '2026-12-30T00:00:00' },
    })
    fireEvent.change(screen.getByLabelText('End Time'), {
      target: { value: '2026-12-30T23:59:59' },
    })
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-4o' }))
    await user.click(screen.getByRole('button', { name: 'Search' }))

    const startTimestamp = Math.floor(
      new Date('2026-12-30T00:00:00').getTime() / 1000
    )
    const endTimestamp = Math.floor(
      new Date('2026-12-30T23:59:59').getTime() / 1000
    )
    await waitFor(() =>
      expect(getTenantRevenueReport).toHaveBeenLastCalledWith(
        expect.objectContaining({
          view: 'events',
          start_timestamp: startTimestamp,
          end_timestamp: endTimestamp,
          model_name: 'gpt-4o',
          page: 1,
        })
      )
    )
    expect(getTenantRevenueReport).toHaveBeenLastCalledWith(
      expect.not.objectContaining({ customer_tenant_id: expect.anything() })
    )

    await user.click(screen.getByRole('button', { name: 'Export CSV' }))
    await waitFor(() =>
      expect(downloadTenantRevenueReport).toHaveBeenCalledWith(
        expect.objectContaining({
          view: 'events',
          start_timestamp: startTimestamp,
          end_timestamp: endTimestamp,
          model_name: 'gpt-4o',
        })
      )
    )
  })

  it('shows root-only cross-tenant filters and paginates', async () => {
    const user = userEvent.setup()
    renderPanel('root')
    expect(await screen.findByText('op-1')).toBeInTheDocument()
    expect(screen.getByLabelText('Customer Tenant')).toBeInTheDocument()
    expect(screen.getByLabelText('Provider Tenant')).toBeInTheDocument()
    expect(screen.getByLabelText('Beneficiary ID')).toBeInTheDocument()

    await user.type(screen.getByLabelText('Customer Tenant'), '9')
    await user.type(screen.getByLabelText('Provider Tenant'), '5')
    await user.type(screen.getByLabelText('Beneficiary ID'), '7')
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(getAdminRevenueReport).toHaveBeenLastCalledWith(
        expect.objectContaining({
          customer_tenant_id: 9,
          provider_tenant_id: 5,
          beneficiary_id: 7,
        })
      )
    )

    await user.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() =>
      expect(getAdminRevenueReport).toHaveBeenLastCalledWith(
        expect.objectContaining({ page: 2 })
      )
    )

    await user.click(screen.getByRole('button', { name: 'Export CSV' }))
    await waitFor(() =>
      expect(downloadAdminRevenueReport).toHaveBeenCalledWith(
        expect.objectContaining({
          customer_tenant_id: 9,
          provider_tenant_id: 5,
          beneficiary_id: 7,
        })
      )
    )
    expect(
      screen.getByText(/does not include batch payables/)
    ).toBeInTheDocument()
    expect(screen.getByText(/no payment-channel refund/)).toBeInTheDocument()
  })
})
