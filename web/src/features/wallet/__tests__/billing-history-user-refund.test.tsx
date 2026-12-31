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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import type { TopupRecord } from '@/features/wallet/types'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

vi.mock('@/hooks/use-admin', () => ({
  useIsAdmin: () => false,
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))

const i18n = createInstance()
const originalConfig = useSystemConfigStore.getState().config

beforeEach(async () => {
  useSystemConfigStore.setState({
    config: {
      ...originalConfig,
      currency: {
        ...originalConfig.currency,
        quotaDisplayType: 'TOKENS',
        quotaPerUnit: 2,
      },
    },
  })
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

afterEach(() => {
  useSystemConfigStore.setState({ config: originalConfig })
  vi.restoreAllMocks()
})

function makeRecord(overrides: Partial<TopupRecord>): TopupRecord {
  return {
    id: 1,
    user_id: 7,
    status: 'success',
    amount: 10,
    money: 10,
    trade_no: 'order',
    payment_method: 'alipay_direct',
    create_time: 1,
    refund_status: '',
    refund_reject_reason: '',
    refund_apply_time: 0,
    refund_time: 0,
    ...overrides,
  }
}

function mockApi(
  records: TopupRecord[],
  selfQuota: number,
  options: { selfError?: boolean; total?: number } = {}
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      if (options.selfError) {
        return {
          data: { success: false, message: 'balance unavailable' },
        } as never
      }
      return {
        data: { success: true, data: { quota: selfQuota } },
      } as never
    }
    return {
      data: {
        success: true,
        data: { total: options.total ?? records.length, items: records },
      },
    } as never
  })
}

async function renderDialog(records: TopupRecord[]) {
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText(records[0].trade_no)
}

it('shows unified statuses, rejection reason, and apply button only for eligible orders', async () => {
  mockApi(
    [
      makeRecord({ id: 1, trade_no: 'order-apply' }),
      makeRecord({
        id: 2,
        trade_no: 'order-pending',
        refund_status: 'pending',
      }),
      makeRecord({
        id: 3,
        trade_no: 'order-refunding',
        refund_status: 'refunding',
      }),
      makeRecord({
        id: 4,
        trade_no: 'order-refunded',
        refund_status: 'refunded',
      }),
      makeRecord({
        id: 5,
        trade_no: 'order-rejected',
        refund_status: 'rejected',
        refund_reject_reason: 'duplicate request',
      }),
      makeRecord({
        id: 6,
        trade_no: 'order-stripe',
        payment_method: 'stripe',
      }),
    ],
    100
  )
  await renderDialog([
    makeRecord({ id: 1, trade_no: 'order-apply' }),
    makeRecord({
      id: 2,
      trade_no: 'order-pending',
      refund_status: 'pending',
    }),
    makeRecord({
      id: 3,
      trade_no: 'order-refunding',
      refund_status: 'refunding',
    }),
    makeRecord({
      id: 4,
      trade_no: 'order-refunded',
      refund_status: 'refunded',
    }),
    makeRecord({
      id: 5,
      trade_no: 'order-rejected',
      refund_status: 'rejected',
      refund_reject_reason: 'duplicate request',
    }),
    makeRecord({
      id: 6,
      trade_no: 'order-stripe',
      payment_method: 'stripe',
    }),
  ])

  expect(screen.getAllByText('Status: Payment successful')).toHaveLength(2)
  expect(screen.getAllByText('Status: Refunding')).toHaveLength(2)
  expect(screen.getByText('Status: Refunded')).toBeVisible()
  expect(screen.getByText('Status: Refund rejected')).toBeVisible()
  expect(screen.queryByText('Refund pending')).not.toBeInTheDocument()
  expect(screen.queryByText('Refund processing')).not.toBeInTheDocument()
  expect(screen.getByText('duplicate request')).toBeVisible()
  expect(
    screen.getAllByRole('button', { name: 'Apply for refund' })
  ).toHaveLength(2)
})

it('fetches history only when open and shows new orders after reopening', async () => {
  let historyCalls = 0
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: { quota: 100 } } } as never
    }
    historyCalls += 1
    const items =
      historyCalls === 1
        ? [
            makeRecord({
              id: 1,
              trade_no: 'order-before-pay',
              status: 'pending',
            }),
          ]
        : [
            makeRecord({
              id: 2,
              trade_no: 'order-new-paid',
              status: 'success',
            }),
          ]
    return {
      data: { success: true, data: { total: items.length, items } },
    } as never
  })

  const { rerender } = render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open={false} onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await waitFor(() => expect(historyCalls).toBe(0))

  rerender(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  expect(await screen.findByText('order-before-pay')).toBeVisible()
  expect(screen.getByText('Status: Pending payment')).toBeVisible()
  expect(historyCalls).toBe(1)

  rerender(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open={false} onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await waitFor(() => expect(historyCalls).toBe(1))

  rerender(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  expect(await screen.findByText('order-new-paid')).toBeVisible()
  expect(screen.getByText('Status: Payment successful')).toBeVisible()
  expect(screen.queryByText('order-before-pay')).not.toBeInTheDocument()
  expect(historyCalls).toBe(2)
})

it('filters refund orders, combines with keyword and resets page to one', async () => {
  const records = [makeRecord({ trade_no: 'order-filter' })]
  const get = mockApi(records, 100, { total: 25 })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-filter')
  const historyUrls = () =>
    get.mock.calls
      .map(([url]) => String(url))
      .filter((url) => url.startsWith('/api/user/topup/self'))

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Next page' }))
  await waitFor(() =>
    expect(historyUrls().some((url) => url.includes('p=2'))).toBe(true)
  )

  await user.click(screen.getByRole('combobox', { name: 'Filter' }))
  await user.click(await screen.findByRole('option', { name: 'Refund orders' }))
  await waitFor(() => {
    const last = historyUrls().at(-1) ?? ''
    expect(last).toContain('p=1')
    expect(last).toContain('refund_status=any')
  })
  expect(screen.getByRole('combobox', { name: 'Filter' })).toHaveTextContent(
    'Refund orders'
  )

  await user.type(
    screen.getByPlaceholderText('Search by order number...'),
    'order-x'
  )
  await waitFor(() => {
    const last = historyUrls().at(-1) ?? ''
    expect(last).toContain('refund_status=any')
    expect(last).toContain('keyword=order-x')
  })

  await user.click(screen.getByRole('combobox', { name: 'Filter' }))
  await user.click(await screen.findByRole('option', { name: 'All orders' }))
  await waitFor(() => {
    const last = historyUrls().at(-1) ?? ''
    expect(last).not.toContain('refund_status')
    expect(last).toContain('keyword=order-x')
  })
})

it('blocks an application locally when the latest balance is insufficient', async () => {
  const records = [makeRecord({ trade_no: 'order-low' })]
  const get = mockApi(records, 19)
  const post = vi.spyOn(api, 'post')
  await renderDialog(records)

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Apply for refund' }))

  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  const message = String(vi.mocked(toast.error).mock.calls[0]?.[0])
  expect(message).toContain('Insufficient balance')
  expect(message).toContain('19')
  expect(message).toContain('20')
  expect(post).not.toHaveBeenCalled()
  expect(screen.queryByText('Confirm Refund Request')).not.toBeInTheDocument()
  expect(get.mock.calls.some(([url]) => url === '/api/user/self')).toBe(true)
})

it('rejects an application when system quota configuration is invalid', async () => {
  useSystemConfigStore.setState({
    config: {
      ...originalConfig,
      currency: {
        ...originalConfig.currency,
        quotaDisplayType: 'TOKENS',
        quotaPerUnit: 0,
      },
    },
  })
  const records = [makeRecord({ trade_no: 'order-bad-config' })]
  const get = mockApi(records, 100)
  const post = vi.spyOn(api, 'post')
  await renderDialog(records)

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Apply for refund' }))

  expect(toast.error).toHaveBeenCalledWith(
    'System quota configuration is invalid'
  )
  expect(post).not.toHaveBeenCalled()
  expect(get.mock.calls.some(([url]) => url === '/api/user/self')).toBe(false)
})

it('opens the confirmation dialog and submits the refund application after balance check', async () => {
  const records = [makeRecord({ trade_no: 'order-confirm' })]
  const get = mockApi(records, 20)
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message_key: 'Refund request submitted' },
  })
  await renderDialog(records)
  const historyCallsBefore = get.mock.calls.filter(
    ([url]) => url !== '/api/user/self'
  ).length

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Apply for refund' }))
  const confirmButton = await screen.findByRole('button', {
    name: 'Confirm Refund Request',
  })
  expect(confirmButton).toBeVisible()
  expect(post).not.toHaveBeenCalled()

  await user.click(confirmButton)
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/refund/apply', {
      trade_no: 'order-confirm',
    })
  )
  await waitFor(() => expect(toast.success).toHaveBeenCalled())
  await waitFor(() => {
    const historyCallsAfter = get.mock.calls.filter(
      ([url]) => url !== '/api/user/self'
    ).length
    expect(historyCallsAfter).toBeGreaterThan(historyCallsBefore)
  })
})

it('shows backend balance errors returned by the refund application', async () => {
  const records = [makeRecord({ trade_no: 'order-backend-low' })]
  mockApi(records, 100)
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: false,
      message: 'Insufficient balance.',
      message_key:
        'Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}',
      message_params: { current_balance: '19', required_quota: '20' },
    },
  })
  await renderDialog(records)

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Apply for refund' }))
  const confirmButton = await screen.findByRole('button', {
    name: 'Confirm Refund Request',
  })
  await user.click(confirmButton)
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/refund/apply', {
      trade_no: 'order-backend-low',
    })
  )
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it('shows an error when the latest balance cannot be loaded', async () => {
  const records = [makeRecord({ trade_no: 'order-self-error' })]
  mockApi(records, 0, { selfError: true })
  await renderDialog(records)

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Apply for refund' }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(screen.queryByText('Confirm Refund Request')).not.toBeInTheDocument()
})

it('allows WeChat direct refund applications without exposing internal failure reasons', async () => {
  const records = [
    makeRecord({
      id: 21,
      trade_no: 'order-wechat-apply',
      payment_method: 'wechat_direct',
    }),
    makeRecord({
      id: 22,
      trade_no: 'order-wechat-refunding',
      payment_method: 'wechat_direct',
      refund_status: 'refunding',
      refund_fail_reason:
        'ABNORMAL: WeChat refund is abnormal, please handle it in the WeChat Pay merchant platform',
    }),
  ]
  mockApi(records, 100)
  await renderDialog(records)

  expect(screen.getAllByText('WeChat Pay').length).toBeGreaterThan(0)
  expect(screen.getByText('Status: Refunding')).toBeVisible()
  expect(
    screen.queryByText(/ABNORMAL: WeChat refund is abnormal/)
  ).not.toBeInTheDocument()
  expect(screen.queryByText(/Refund failure reason/)).not.toBeInTheDocument()
  expect(
    screen.getAllByRole('button', { name: 'Apply for refund' })
  ).toHaveLength(1)
})

it('opens the bank transfer panel from history and never offers refunds for bank orders', async () => {
  const records = [
    makeRecord({
      id: 51,
      trade_no: 'bt-unsubmitted',
      status: 'pending',
      payment_method: 'bank_transfer',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: '',
        submitted_at: 0,
        has_receipt: false,
      },
    }),
    makeRecord({
      id: 52,
      trade_no: 'bt-rejected',
      status: 'failed',
      payment_method: 'bank_transfer',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: 'rejected',
        reject_reason: 'blurry receipt',
        submitted_at: 100,
        reviewed_at: 200,
        has_receipt: true,
      },
    }),
    makeRecord({
      id: 53,
      trade_no: 'bt-in-review',
      status: 'pending',
      payment_method: 'bank_transfer',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: 'pending',
        submitted_at: 100,
        has_receipt: true,
      },
    }),
    makeRecord({
      id: 54,
      trade_no: 'bt-approved',
      status: 'success',
      payment_method: 'bank_transfer',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: 'approved',
        submitted_at: 100,
        reviewed_at: 200,
        has_receipt: true,
      },
    }),
  ]
  mockApi(records, 100)
  const onOpenChange = vi.fn()
  const onOpenBankTransfer = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog
        open
        onOpenChange={onOpenChange}
        onOpenBankTransfer={onOpenBankTransfer}
      />
    </I18nextProvider>
  )
  await screen.findByText('bt-unsubmitted')

  expect(screen.getByText('Status: Pending submission')).toBeVisible()
  expect(screen.getByText('Status: Pending review')).toBeVisible()
  expect(screen.getByText('Status: Rejected')).toBeVisible()
  expect(screen.getByText('Status: Payment successful')).toBeVisible()
  expect(screen.getByText('blurry receipt')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Apply for refund' })
  ).not.toBeInTheDocument()

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Fill in payment info' }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
  expect(onOpenBankTransfer).toHaveBeenCalledWith('bt-unsubmitted')

  await user.click(
    screen.getByRole('button', { name: 'Resubmit payment info' })
  )
  expect(onOpenBankTransfer).toHaveBeenLastCalledWith('bt-rejected')
})
