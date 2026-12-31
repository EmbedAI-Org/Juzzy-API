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
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import type { TopupRecord } from '@/features/wallet/types'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

vi.mock('@/hooks/use-admin', () => ({
  useIsAdmin: () => true,
}))

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

afterEach(() => vi.restoreAllMocks())

function makeRecord(overrides: Partial<TopupRecord>): TopupRecord {
  return {
    id: 1,
    user_id: 7,
    status: 'pending',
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

function mockAdminApi(records: TopupRecord[]) {
  return vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { total: records.length, items: records },
    },
  } as never)
}

async function renderBillingHistory(records: TopupRecord[]) {
  const get = mockAdminApi(records)
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText(records[0].trade_no)
  return get
}

it('shows Complete Order only for pending and expired Alipay direct orders', async () => {
  await renderBillingHistory([
    makeRecord({ id: 1, trade_no: 'order-pending-alipay' }),
    makeRecord({
      id: 2,
      status: 'expired',
      trade_no: 'order-expired-alipay',
    }),
    makeRecord({
      id: 3,
      status: 'expired',
      trade_no: 'order-expired-stripe',
      payment_method: 'stripe',
    }),
    makeRecord({
      id: 4,
      status: 'success',
      trade_no: 'order-success-alipay',
    }),
  ])

  expect(
    screen.getAllByRole('button', { name: 'Complete Order' })
  ).toHaveLength(2)
  expect(
    screen.getAllByRole('button', { name: 'Force Complete' })
  ).toHaveLength(2)
})

it('shows a single unified status per order', async () => {
  await renderBillingHistory([
    makeRecord({
      id: 1,
      trade_no: 'order-pending',
      status: 'pending',
    }),
    makeRecord({ id: 2, trade_no: 'order-expired', status: 'expired' }),
    makeRecord({ id: 3, trade_no: 'order-failed', status: 'failed' }),
    makeRecord({
      id: 4,
      trade_no: 'order-success',
      status: 'success',
    }),
    makeRecord({
      id: 5,
      trade_no: 'order-refund-pending',
      status: 'success',
      refund_status: 'pending',
    }),
    makeRecord({
      id: 6,
      trade_no: 'order-refunding',
      status: 'success',
      refund_status: 'refunding',
    }),
    makeRecord({
      id: 7,
      trade_no: 'order-refunded',
      status: 'success',
      refund_status: 'refunded',
    }),
    makeRecord({
      id: 8,
      trade_no: 'order-rejected',
      status: 'success',
      refund_status: 'rejected',
      refund_reject_reason: 'duplicate request',
    }),
  ])

  expect(screen.getByText('Status: Pending payment')).toBeVisible()
  expect(screen.getByText('Status: Expired')).toBeVisible()
  expect(screen.getByText('Status: Payment failed')).toBeVisible()
  expect(screen.getByText('Status: Payment successful')).toBeVisible()
  expect(screen.getAllByText('Status: Refunding')).toHaveLength(2)
  expect(screen.getByText('Status: Refunded')).toBeVisible()
  expect(screen.getByText('Status: Refund rejected')).toBeVisible()
  expect(screen.getByText('duplicate request')).toBeVisible()
})

it('does not embed refund management in the billing history dialog', async () => {
  await renderBillingHistory([makeRecord({ trade_no: 'history-order' })])

  expect(
    screen.queryByRole('button', { name: /Refund Management/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Approve Refund' })
  ).not.toBeInTheDocument()
})

it('requires the force completion acknowledgement and sends force=true', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true },
  })
  await renderBillingHistory([
    makeRecord({
      id: 2,
      status: 'expired',
      trade_no: 'order-expired-alipay',
    }),
  ])

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Force Complete' }))

  const confirm = screen.getByRole('button', {
    name: 'Confirm Force Complete',
  })
  expect(confirm).toBeDisabled()

  await user.click(screen.getByRole('checkbox'))
  expect(confirm).toBeEnabled()
  await user.click(confirm)

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/complete', {
      trade_no: 'order-expired-alipay',
      force: true,
    })
  )
})

it('shows Complete Order but not Force Complete for expired WeChat direct orders', async () => {
  await renderBillingHistory([
    makeRecord({
      id: 31,
      status: 'expired',
      payment_method: 'wechat_direct',
      trade_no: 'order-expired-wechat',
    }),
  ])

  expect(
    screen.getAllByRole('button', { name: 'Complete Order' })
  ).toHaveLength(1)
  expect(
    screen.queryByRole('button', { name: 'Force Complete' })
  ).not.toBeInTheDocument()
})

it('shows internal refund failure reasons to administrators in billing history', async () => {
  await renderBillingHistory([
    makeRecord({
      id: 41,
      status: 'success',
      payment_method: 'wechat_direct',
      trade_no: 'order-admin-refund-failed',
      refund_status: 'rejected',
      refund_fail_reason:
        'ABNORMAL: WeChat refund is abnormal, please handle it in the WeChat Pay merchant platform',
    }),
  ])

  expect(screen.getByText(/Refund failure reason/)).toBeVisible()
  expect(screen.getByText(/ABNORMAL: WeChat refund is abnormal/)).toBeVisible()
})

it('hides admin completion actions for bank transfer orders', async () => {
  await renderBillingHistory([
    makeRecord({
      id: 61,
      status: 'pending',
      payment_method: 'bank_transfer',
      trade_no: 'bt-pending',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: '',
        submitted_at: 0,
        has_receipt: false,
      },
    }),
    makeRecord({
      id: 62,
      status: 'expired',
      payment_method: 'bank_transfer',
      trade_no: 'bt-expired',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: '',
        submitted_at: 0,
        has_receipt: false,
      },
    }),
    makeRecord({
      id: 63,
      status: 'success',
      payment_method: 'bank_transfer',
      trade_no: 'bt-success',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: 'approved',
        submitted_at: 100,
        reviewed_at: 200,
        has_receipt: true,
      },
    }),
  ])

  expect(
    screen.queryByRole('button', { name: 'Complete Order' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Force Complete' })
  ).not.toBeInTheDocument()
})

it('does not show user continue payment or close order actions for administrator history', async () => {
  await renderBillingHistory([
    makeRecord({
      id: 71,
      status: 'pending',
      payment_method: 'alipay_direct',
      trade_no: 'admin-alipay-pending',
    }),
    makeRecord({
      id: 72,
      status: 'pending',
      payment_method: 'wechat_direct',
      trade_no: 'admin-wechat-pending',
    }),
    makeRecord({
      id: 73,
      status: 'pending',
      payment_method: 'bank_transfer',
      trade_no: 'admin-bank-pending',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: '',
        submitted_at: 0,
        has_receipt: false,
      },
    }),
  ])

  expect(
    screen.queryByRole('button', { name: 'Continue payment' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Close order' })
  ).not.toBeInTheDocument()
})
