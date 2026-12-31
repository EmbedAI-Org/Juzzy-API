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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { Wallet } from '@/features/wallet'
import type { TopupRecord } from '@/features/wallet/types'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api, getSelf } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

vi.mock('@/hooks/use-admin', () => ({ useIsAdmin: () => false }))
vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({ status: { price: 1 } }),
}))
vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    currency: { quotaDisplayType: 'USD', usdExchangeRate: 1 },
  }),
}))
vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))
vi.mock('@/components/layout', () => {
  const SectionPageLayout = (props: { children?: ReactNode }) => (
    <div>{props.children}</div>
  )
  SectionPageLayout.Title = (props: { children?: ReactNode }) => (
    <h1>{props.children}</h1>
  )
  SectionPageLayout.Content = (props: { children?: ReactNode }) => (
    <div>{props.children}</div>
  )
  return { SectionPageLayout }
})
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, getSelf: vi.fn() }
})
vi.mock('@/features/wallet/hooks', () => ({
  useTopupInfo: () => ({
    topupInfo: null,
    presetAmounts: [],
    loading: false,
  }),
  usePayment: () => ({
    amount: 0,
    calculating: false,
    processing: false,
    calculatePaymentAmount: vi.fn(),
    processPayment: vi.fn(),
  }),
  useAffiliate: () => ({
    affiliateLink: '',
    loading: false,
    transferQuota: vi.fn(),
    transferring: false,
  }),
  useRedemption: () => ({ redeeming: false, redeemCode: vi.fn() }),
  useCreemPayment: () => ({
    processing: false,
    processCreemPayment: vi.fn(),
  }),
  useWaffoPayment: () => ({ processing: false, processWaffoPayment: vi.fn() }),
  useWaffoPancakePayment: () => ({
    processing: false,
    processWaffoPancakePayment: vi.fn(),
  }),
  useAlipayPayment: () => ({
    processing: false,
    startAlipayPayment: vi.fn(),
  }),
  useWechatPayment: () => ({
    processing: false,
    startWechatPayment: vi.fn(),
  }),
}))
vi.mock('@/features/wallet/hooks/use-refund-pending-count', () => ({
  useRefundPendingCount: () => ({
    pendingRefundCount: 0,
    refreshPendingRefundCount: vi.fn(),
  }),
}))
vi.mock('@/features/wallet/components/recharge-form-card', () => ({
  RechargeFormCard: (props: { onOpenBilling?: () => void }) => (
    <button type='button' onClick={props.onOpenBilling}>
      Order History
    </button>
  ),
}))
vi.mock('@/features/wallet/components/wallet-stats-card', () => ({
  WalletStatsCard: () => null,
}))
vi.mock('@/features/wallet/components/subscription-plans-card', () => ({
  SubscriptionPlansCard: () => null,
}))
vi.mock('@/features/wallet/components/affiliate-rewards-card', () => ({
  AffiliateRewardsCard: () => null,
}))
vi.mock('@/features/wallet/components/dialogs/payment-confirm-dialog', () => ({
  PaymentConfirmDialog: () => null,
}))
vi.mock('@/features/wallet/components/dialogs/transfer-dialog', () => ({
  TransferDialog: () => null,
}))
vi.mock(
  '@/features/wallet/components/dialogs/refund-management-dialog',
  () => ({
    RefundManagementDialog: () => null,
  })
)
vi.mock('@/features/wallet/components/dialogs/creem-confirm-dialog', () => ({
  CreemConfirmDialog: () => null,
}))

const i18n = createInstance()
const originalConfig = useSystemConfigStore.getState().config

beforeEach(async () => {
  useSystemConfigStore.setState({
    config: {
      ...originalConfig,
      currency: {
        ...originalConfig.currency,
        quotaDisplayType: 'USD',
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
  vi.mocked(getSelf).mockResolvedValue({
    success: true,
    data: { quota: 100 },
  } as never)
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
    payment_method: 'wechat_direct',
    create_time: 1,
    refund_status: '',
    refund_reject_reason: '',
    refund_apply_time: 0,
    refund_time: 0,
    ...overrides,
  }
}

it('refreshes open billing history after Alipay and WeChat payment success messages', async () => {
  let historyCalls = 0
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: { quota: 100 } } } as never
    }
    historyCalls += 1
    let tradeNo = 'order-after-alipay'
    if (historyCalls === 1) {
      tradeNo = 'order-before-pay'
    } else if (historyCalls === 2) {
      tradeNo = 'order-after-wechat'
    }
    return {
      data: {
        success: true,
        data: {
          total: 1,
          items: [
            makeRecord({
              id: historyCalls,
              trade_no: tradeNo,
              status: historyCalls === 1 ? 'pending' : 'success',
            }),
          ],
        },
      },
    } as never
  })

  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
  const user = userEvent.setup()
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(1))
  expect(historyCalls).toBe(0)

  await user.click(await screen.findByRole('button', { name: 'Order History' }))
  expect(await screen.findByText('order-before-pay')).toBeVisible()
  expect(historyCalls).toBe(1)

  await act(async () => {
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        data: { type: 'wechat-payment-success' },
      })
    )
  })
  expect(await screen.findByText('order-after-wechat')).toBeVisible()
  expect(historyCalls).toBe(2)
  expect(getSelf).toHaveBeenCalledTimes(2)

  await act(async () => {
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        data: { type: 'alipay-payment-success' },
      })
    )
  })
  expect(await screen.findByText('order-after-alipay')).toBeVisible()
  expect(historyCalls).toBe(3)
  expect(getSelf).toHaveBeenCalledTimes(3)
})

it('passes wallet refresh into billing history so resume success refreshes user balance', async () => {
  let historyCalls = 0
  vi.spyOn(api, 'get').mockImplementation(async () => {
    historyCalls += 1
    return {
      data: {
        success: true,
        data: {
          total: 1,
          items: [
            makeRecord({
              trade_no: 'order-wallet-resume',
              status: 'pending',
              payment_method: 'alipay_direct',
            }),
          ],
        },
      },
    } as never
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        trade_no: 'order-wallet-resume',
        status: 'success',
        payment_method: 'alipay_direct',
      },
    },
  } as never)
  vi.spyOn(window, 'open').mockReturnValue(null)

  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
  const user = userEvent.setup()
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(1))
  await user.click(await screen.findByRole('button', { name: 'Order History' }))
  expect(await screen.findByText('order-wallet-resume')).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Continue payment' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/topup/resume',
      { trade_no: 'order-wallet-resume' },
      expect.objectContaining({ skipBusinessError: true })
    )
  )
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(2))
  expect(historyCalls).toBeGreaterThanOrEqual(2)
})
