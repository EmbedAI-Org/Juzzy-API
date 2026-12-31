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
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { getSelf } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

const mocks = vi.hoisted(() => ({
  calculatePaymentAmount: vi.fn(async () => 0),
  processPayment: vi.fn(async () => true),
  refreshBank: vi.fn(async () => {}),
  refreshRefund: vi.fn(async () => {}),
  topupInfo: {
    enable_online_topup: false,
    enable_bank_transfer_topup: true,
    bank_transfer_min_topup: 10,
    bank_transfer_eligible: true,
    bank_transfer_ineligible_reason: '',
    enable_stripe_topup: false,
    pay_methods: [
      { name: 'Alipay', type: 'alipay_direct', min_topup: 1 },
      { name: 'Bank Transfer', type: 'bank_transfer', min_topup: 50 },
    ],
    min_topup: 10,
    stripe_min_topup: 1,
    amount_options: [],
    discount: {},
    enable_redemption: false,
  },
}))

vi.mock('@/hooks/use-admin', () => ({ useIsAdmin: () => true }))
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
vi.mock('@/features/wallet/hooks', async () => {
  const React = await import('react')
  return {
    useTopupInfo: () => ({
      topupInfo: mocks.topupInfo,
      presetAmounts: [],
      loading: false,
    }),
    usePayment: () => {
      const [amount, setAmount] = React.useState(0)
      const [calculating, setCalculating] = React.useState(false)
      const calculatePaymentAmount = React.useCallback(
        async (topupAmount: number, paymentType: string) => {
          setCalculating(true)
          try {
            const result = await mocks.calculatePaymentAmount(
              topupAmount,
              paymentType
            )
            setAmount(result)
            return result
          } finally {
            setCalculating(false)
          }
        },
        []
      )
      return {
        amount,
        calculating,
        processing: false,
        calculatePaymentAmount,
        processPayment: mocks.processPayment,
      }
    },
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
    useWaffoPayment: () => ({
      processing: false,
      processWaffoPayment: vi.fn(),
    }),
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
  }
})
vi.mock('@/features/wallet/hooks/use-refund-pending-count', () => ({
  useRefundPendingCount: () => ({
    pendingRefundCount: 0,
    refreshPendingRefundCount: mocks.refreshRefund,
  }),
}))
vi.mock('@/features/wallet/hooks/use-bank-transfer-pending-count', () => ({
  useBankTransferPendingCount: () => ({
    pendingBankTransferCount: 2,
    refreshPendingBankTransferCount: mocks.refreshBank,
  }),
}))
vi.mock('@/features/wallet/components/recharge-form-card', () => ({
  RechargeFormCard: (props: {
    bankTransferMode?: boolean
    bankTransferTradeNo?: string | null
    paymentAmount?: number
    paymentLoading?: string | null
    calculating?: boolean
    pendingBankTransferCount?: number
    onPaymentMethodSelect: (method: {
      name: string
      type: string
      min_topup: number
    }) => void
    onOpenBankTransferManagement?: () => void
    onOpenBilling?: () => void
  }) => (
    <div>
      <div data-testid='bank-mode'>{props.bankTransferMode ? 'on' : 'off'}</div>
      <div data-testid='bank-trade'>{props.bankTransferTradeNo ?? ''}</div>
      <div data-testid='bank-pending'>{props.pendingBankTransferCount}</div>
      <div data-testid='payment-amount'>{props.paymentAmount}</div>
      <div data-testid='payment-loading'>{props.paymentLoading ?? ''}</div>
      <div data-testid='calculating'>{props.calculating ? 'on' : 'off'}</div>
      <button
        type='button'
        onClick={() =>
          props.onPaymentMethodSelect({
            name: 'Bank Transfer',
            type: 'bank_transfer',
            min_topup: 50,
          })
        }
      >
        Select Bank
      </button>
      <button
        type='button'
        onClick={() =>
          props.onPaymentMethodSelect({
            name: 'Alipay',
            type: 'alipay_direct',
            min_topup: 1,
          })
        }
      >
        Select Alipay
      </button>
      <button type='button' onClick={props.onOpenBankTransferManagement}>
        Manage Bank
      </button>
      <button type='button' onClick={props.onOpenBilling}>
        Open History
      </button>
    </div>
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
  PaymentConfirmDialog: (props: { open: boolean }) => (
    <div data-testid='confirm-open'>{props.open ? 'open' : 'closed'}</div>
  ),
}))
vi.mock('@/features/wallet/components/dialogs/transfer-dialog', () => ({
  TransferDialog: () => null,
}))
vi.mock('@/features/wallet/components/dialogs/creem-confirm-dialog', () => ({
  CreemConfirmDialog: () => null,
}))
vi.mock(
  '@/features/wallet/components/dialogs/refund-management-dialog',
  () => ({
    RefundManagementDialog: () => null,
  })
)
vi.mock(
  '@/features/wallet/components/dialogs/bank-transfer-management-dialog',
  () => ({
    BankTransferManagementDialog: (props: { open: boolean }) => (
      <div data-testid='bank-management-open'>
        {props.open ? 'open' : 'closed'}
      </div>
    ),
  })
)
vi.mock('@/features/wallet/components/dialogs/billing-history-dialog', () => ({
  BillingHistoryDialog: (props: {
    open: boolean
    onOpenBankTransfer?: (tradeNo: string) => void
  }) => (
    <div>
      <div data-testid='billing-open'>{props.open ? 'open' : 'closed'}</div>
      <button
        type='button'
        onClick={() => props.onOpenBankTransfer?.('BT-HISTORY-1')}
      >
        Reopen Bank Order
      </button>
    </div>
  ),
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
  mocks.calculatePaymentAmount.mockReset()
  mocks.calculatePaymentAmount.mockResolvedValue(0)
  mocks.refreshBank.mockClear()
})

afterEach(() => {
  useSystemConfigStore.setState({ config: originalConfig })
  vi.restoreAllMocks()
})

it('recalculates the bank amount when selecting bank transfer without opening confirmation and restores other methods', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(mocks.calculatePaymentAmount).toHaveBeenCalledWith(
      10,
      'alipay_direct'
    )
  )
  mocks.calculatePaymentAmount.mockClear()
  mocks.calculatePaymentAmount.mockResolvedValueOnce(9.75)

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Select Bank' }))
  await waitFor(() =>
    expect(mocks.calculatePaymentAmount).toHaveBeenCalledWith(
      10,
      'bank_transfer'
    )
  )
  await waitFor(() =>
    expect(screen.getByTestId('payment-amount')).toHaveTextContent('9.75')
  )
  expect(screen.getByTestId('bank-mode')).toHaveTextContent('on')
  expect(screen.getByTestId('bank-trade')).toHaveTextContent('')
  expect(screen.getByTestId('confirm-open')).toHaveTextContent('closed')
  expect(screen.getByTestId('payment-loading')).toHaveTextContent('')
  expect(screen.getByTestId('calculating')).toHaveTextContent('off')

  await user.click(screen.getByRole('button', { name: 'Select Alipay' }))
  await waitFor(() =>
    expect(screen.getByTestId('confirm-open')).toHaveTextContent('open')
  )
  expect(screen.getByTestId('bank-mode')).toHaveTextContent('off')
  expect(mocks.calculatePaymentAmount).toHaveBeenLastCalledWith(
    10,
    'alipay_direct'
  )
})

it('keeps the bank panel in calculating state until the amount request finishes', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(mocks.calculatePaymentAmount).toHaveBeenCalledWith(
      10,
      'alipay_direct'
    )
  )
  mocks.calculatePaymentAmount.mockClear()
  let resolveCalculation: (amount: number) => void = () => {}
  mocks.calculatePaymentAmount.mockImplementationOnce(
    () =>
      new Promise<number>((resolve) => {
        resolveCalculation = resolve
      })
  )

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Select Bank' }))
  await waitFor(() =>
    expect(screen.getByTestId('payment-loading')).toHaveTextContent(
      'bank_transfer'
    )
  )
  expect(screen.getByTestId('bank-mode')).toHaveTextContent('on')
  expect(screen.getByTestId('calculating')).toHaveTextContent('on')
  expect(screen.getByTestId('confirm-open')).toHaveTextContent('closed')

  await act(async () => {
    resolveCalculation(8.25)
  })
  await waitFor(() =>
    expect(screen.getByTestId('payment-amount')).toHaveTextContent('8.25')
  )
  expect(screen.getByTestId('payment-loading')).toHaveTextContent('')
  expect(screen.getByTestId('calculating')).toHaveTextContent('off')
  expect(screen.getByTestId('confirm-open')).toHaveTextContent('closed')
})

it('reopens a bank order from history in the inline panel and opens bank transfer management', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
  await waitFor(() => expect(getSelf).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(mocks.calculatePaymentAmount).toHaveBeenCalledWith(
      10,
      'alipay_direct'
    )
  )
  mocks.calculatePaymentAmount.mockClear()
  const user = userEvent.setup()

  await user.click(screen.getByRole('button', { name: 'Open History' }))
  expect(screen.getByTestId('billing-open')).toHaveTextContent('open')
  await user.click(screen.getByRole('button', { name: 'Reopen Bank Order' }))
  expect(screen.getByTestId('billing-open')).toHaveTextContent('closed')
  expect(screen.getByTestId('bank-mode')).toHaveTextContent('on')
  expect(screen.getByTestId('bank-trade')).toHaveTextContent('BT-HISTORY-1')
  expect(mocks.calculatePaymentAmount).not.toHaveBeenCalled()
  expect(screen.getByTestId('confirm-open')).toHaveTextContent('closed')

  expect(screen.getByTestId('bank-pending')).toHaveTextContent('2')
  await user.click(screen.getByRole('button', { name: 'Manage Bank' }))
  expect(screen.getByTestId('bank-management-open')).toHaveTextContent('open')
  expect(mocks.refreshBank).toHaveBeenCalled()
})
