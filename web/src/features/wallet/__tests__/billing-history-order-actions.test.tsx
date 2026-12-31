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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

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
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}))

const i18n = createInstance()
const originalConfig = useSystemConfigStore.getState().config
const originalLocation = window.location
const ALIPAY_URL =
  'https://openapi-sandbox.dl.alipaydev.com/gateway.do?method=alipay.trade.page.pay'
const WECHAT_CODE_URL = 'weixin://wxpay/bizpayurl?pr=resume'

function makeRecord(overrides: Partial<TopupRecord> = {}): TopupRecord {
  return {
    id: 1,
    user_id: 7,
    amount: 10,
    money: 10,
    trade_no: 'order',
    payment_method: 'alipay_direct',
    create_time: 1,
    status: 'pending',
    refund_status: '',
    refund_reject_reason: '',
    refund_apply_time: 0,
    refund_time: 0,
    ...overrides,
  }
}

function makePayWindow() {
  return { location: { replace: vi.fn(), href: '' }, close: vi.fn() }
}

function mockHistoryApi(records: TopupRecord[]) {
  const state = { records: [...records] }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: { quota: 100 } } } as never
    }
    return {
      data: {
        success: true,
        data: { total: state.records.length, items: state.records },
      },
    } as never
  })
  return { get, state }
}

async function renderHistory(
  records: TopupRecord[],
  options: { onWalletRefresh?: () => void } = {}
) {
  const mocked = mockHistoryApi(records)
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog
        open
        onOpenChange={vi.fn()}
        onOpenBankTransfer={vi.fn()}
        onWalletRefresh={options.onWalletRefresh}
      />
    </I18nextProvider>
  )
  await screen.findByText(records[0].trade_no)
  return mocked
}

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
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: {
      href: '',
      origin: 'https://merchant.example.com',
      replace: vi.fn(),
      assign: vi.fn(),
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
  cleanup()
  useSystemConfigStore.setState({ config: originalConfig })
  vi.restoreAllMocks()
  vi.clearAllMocks()
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: originalLocation,
  })
})

describe('BillingHistoryDialog order actions', () => {
  it('shows continue payment and close order only for eligible pending direct and unsubmitted bank orders', async () => {
    await renderHistory([
      makeRecord({ id: 1, trade_no: 'alipay-pending' }),
      makeRecord({
        id: 2,
        trade_no: 'wechat-pending',
        payment_method: 'wechat_direct',
      }),
      makeRecord({ id: 3, trade_no: 'alipay-success', status: 'success' }),
      makeRecord({ id: 4, trade_no: 'alipay-closed', status: 'closed' }),
      makeRecord({ id: 5, trade_no: 'alipay-expired', status: 'expired' }),
      makeRecord({ id: 6, trade_no: 'alipay-failed', status: 'failed' }),
      makeRecord({
        id: 7,
        trade_no: 'stripe-pending',
        payment_method: 'stripe',
        status: 'pending',
      }),
      makeRecord({
        id: 8,
        trade_no: 'bank-unsubmitted',
        payment_method: 'bank_transfer',
        bank_transfer: {
          pay_amount_fen: 1000,
          review_status: '',
          submitted_at: 0,
          has_receipt: false,
        },
      }),
      makeRecord({
        id: 9,
        trade_no: 'bank-review',
        payment_method: 'bank_transfer',
        bank_transfer: {
          pay_amount_fen: 1000,
          review_status: 'pending',
          submitted_at: 100,
          has_receipt: true,
        },
      }),
      makeRecord({
        id: 10,
        trade_no: 'bank-rejected',
        payment_method: 'bank_transfer',
        status: 'failed',
        bank_transfer: {
          pay_amount_fen: 1000,
          review_status: 'rejected',
          reject_reason: 'blurry',
          submitted_at: 100,
          reviewed_at: 200,
          has_receipt: true,
        },
      }),
      makeRecord({
        id: 11,
        trade_no: 'bank-approved',
        payment_method: 'bank_transfer',
        status: 'success',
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
      screen.getAllByRole('button', { name: 'Continue payment' })
    ).toHaveLength(2)
    expect(screen.getAllByRole('button', { name: 'Close order' })).toHaveLength(
      3
    )
    expect(
      screen.getAllByRole('button', { name: 'Fill in payment info' })
    ).toHaveLength(1)
    expect(
      screen.getAllByRole('button', { name: 'Resubmit payment info' })
    ).toHaveLength(1)
    expect(screen.getByText('Status: Closed')).toBeVisible()
    expect(screen.getByText('Status: Pending submission')).toBeVisible()
  })

  it('resumes a pending Alipay order in a new tab with the saved pay URL', async () => {
    await renderHistory([makeRecord({ trade_no: 'alipay-resume' })])
    const payWindow = makePayWindow()
    const open = vi
      .spyOn(window, 'open')
      .mockReturnValue(payWindow as unknown as Window)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'alipay-resume',
          status: 'pending',
          payment_method: 'alipay_direct',
          pay_url: ALIPAY_URL,
          expires_at: 1700000000,
        },
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Continue payment' }))
    await waitFor(() => expect(post).toHaveBeenCalled())
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(post).toHaveBeenCalledWith(
      '/api/user/topup/resume',
      { trade_no: 'alipay-resume' },
      expect.objectContaining({ skipBusinessError: true })
    )
    const expected = new URL('/payment/alipay', 'https://merchant.example.com')
    expected.searchParams.set('trade_no', 'alipay-resume')
    expected.hash = new URLSearchParams({ pay_url: ALIPAY_URL }).toString()
    await waitFor(() =>
      expect(payWindow.location.replace).toHaveBeenCalledWith(
        expected.toString()
      )
    )
    expect(payWindow.close).not.toHaveBeenCalled()
  })

  it('resumes a pending WeChat order in a new tab with code URL and expiry', async () => {
    await renderHistory([
      makeRecord({
        trade_no: 'wechat-resume',
        payment_method: 'wechat_direct',
      }),
    ])
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'wechat-resume',
          status: 'pending',
          payment_method: 'wechat_direct',
          code_url: WECHAT_CODE_URL,
          expires_at: 1700000000,
        },
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Continue payment' }))
    const expected = new URL('/payment/wechat', 'https://merchant.example.com')
    expected.searchParams.set('trade_no', 'wechat-resume')
    expected.hash = new URLSearchParams({
      code_url: WECHAT_CODE_URL,
      expires_at: '1700000000',
    }).toString()
    await waitFor(() =>
      expect(payWindow.location.replace).toHaveBeenCalledWith(
        expected.toString()
      )
    )
  })

  it.each([
    ['success', 'Payment successful', 'success'],
    ['expired', 'Order expired', 'error'],
    ['closed', 'Order closed', 'error'],
    ['failed', 'Payment failed', 'error'],
  ] as const)(
    'closes the blank tab, refreshes and shows feedback for resume status %s',
    async (status, message, level) => {
      const { get } = await renderHistory([
        makeRecord({ trade_no: 'alipay-terminal-resume' }),
      ])
      const payWindow = makePayWindow()
      vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
      const post = vi.spyOn(api, 'post').mockResolvedValue({
        data: {
          success: true,
          data: {
            trade_no: 'alipay-terminal-resume',
            status,
            payment_method: 'alipay_direct',
          },
        },
      } as never)

      const user = userEvent.setup()
      await user.click(screen.getByRole('button', { name: 'Continue payment' }))
      await waitFor(() => expect(payWindow.close).toHaveBeenCalled())
      if (level === 'success') {
        expect(toast.success).toHaveBeenCalledWith(message)
      } else {
        expect(toast.error).toHaveBeenCalledWith(message)
      }
      await waitFor(() =>
        expect(
          get.mock.calls.filter(([url]) => url !== '/api/user/self').length
        ).toBeGreaterThanOrEqual(2)
      )
      expect(post).toHaveBeenCalledWith(
        '/api/user/topup/resume',
        { trade_no: 'alipay-terminal-resume' },
        expect.objectContaining({ skipBusinessError: true })
      )
    }
  )

  it('refreshes the wallet when resume confirms payment success', async () => {
    const onWalletRefresh = vi.fn()
    const { get } = await renderHistory(
      [makeRecord({ trade_no: 'alipay-resume-wallet' })],
      { onWalletRefresh }
    )
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'alipay-resume-wallet',
          status: 'success',
          payment_method: 'alipay_direct',
        },
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Continue payment' }))
    await waitFor(() => expect(onWalletRefresh).toHaveBeenCalledTimes(1))
    expect(payWindow.close).toHaveBeenCalled()
    expect(toast.success).toHaveBeenCalledWith('Payment successful')
    await waitFor(() =>
      expect(
        get.mock.calls.filter(([url]) => url !== '/api/user/self').length
      ).toBeGreaterThanOrEqual(2)
    )
  })

  it('refreshes the wallet when close reports the order was already paid', async () => {
    const onWalletRefresh = vi.fn()
    await renderHistory([makeRecord({ trade_no: 'alipay-close-wallet' })], {
      onWalletRefresh,
    })
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message_key: 'Order has been paid and cannot be closed',
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Close order' }))
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(onWalletRefresh).toHaveBeenCalledTimes(1))
    expect(toast.error).toHaveBeenCalledWith(
      'Order has been paid and cannot be closed'
    )
  })

  it('closes the blank tab, refreshes and shows server errors when resume fails', async () => {
    const { get } = await renderHistory([
      makeRecord({ trade_no: 'alipay-resume-error' }),
    ])
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message_key:
          'Payment link is unavailable for this order. Please close it and create a new order.',
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Continue payment' }))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'Payment link is unavailable for this order. Please close it and create a new order.'
      )
    )
    expect(payWindow.close).toHaveBeenCalled()
    expect(
      get.mock.calls.filter(([url]) => url !== '/api/user/self').length
    ).toBeGreaterThanOrEqual(2)
  })

  it('falls back to current page navigation when the resume popup is blocked', async () => {
    await renderHistory([makeRecord({ trade_no: 'alipay-popup-blocked' })])
    vi.spyOn(window, 'open').mockReturnValue(null)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'alipay-popup-blocked',
          status: 'pending',
          payment_method: 'alipay_direct',
          pay_url: ALIPAY_URL,
        },
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Continue payment' }))
    const expected = new URL('/payment/alipay', 'https://merchant.example.com')
    expected.searchParams.set('trade_no', 'alipay-popup-blocked')
    expected.hash = new URLSearchParams({ pay_url: ALIPAY_URL }).toString()
    await waitFor(() => expect(window.location.href).toBe(expected.toString()))
  })

  it('confirms and closes a pending direct order, then refreshes history to Closed', async () => {
    const record = makeRecord({ trade_no: 'alipay-close' })
    const { get, state } = await renderHistory([record])
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/topup/close') {
        state.records = state.records.map((item) =>
          item.trade_no === record.trade_no
            ? { ...item, status: 'closed' }
            : item
        )
        return {
          data: {
            success: true,
            data: { trade_no: record.trade_no, status: 'closed' },
          },
        } as never
      }
      throw new Error(`unexpected url ${url}`)
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Close order' }))
    expect(
      screen.getByText(
        'Are you sure you want to close this order? You will not be able to continue paying it.'
      )
    ).toBeVisible()
    expect(post).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/user/topup/close',
        { trade_no: 'alipay-close' },
        expect.objectContaining({ skipBusinessError: true })
      )
    )
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Order closed')
    )
    expect(await screen.findByText('Status: Closed')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Close order' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Continue payment' })
    ).not.toBeInTheDocument()
    expect(
      get.mock.calls.filter(([url]) => url !== '/api/user/self').length
    ).toBeGreaterThanOrEqual(2)
  })

  it('shows an error and keeps the pending status when closing a direct order fails', async () => {
    await renderHistory([makeRecord({ trade_no: 'alipay-close-fail' })])
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message_key: 'Order has been paid and cannot be closed',
      },
    } as never)

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Close order' }))
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'Order has been paid and cannot be closed'
      )
    )
    expect(post).toHaveBeenCalled()
    const userAfter = userEvent.setup()
    await userAfter.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.getByText('Status: Pending payment')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Close order' })
    ).toBeInTheDocument()
  })

  it('closes an unsubmitted bank transfer order from history and refreshes to Closed', async () => {
    const record = makeRecord({
      trade_no: 'bank-close-history',
      payment_method: 'bank_transfer',
      bank_transfer: {
        pay_amount_fen: 1000,
        review_status: '',
        submitted_at: 0,
        has_receipt: false,
      },
    })
    const { state } = await renderHistory([record])
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/bank-transfer/close') {
        state.records = state.records.map((item) =>
          item.trade_no === record.trade_no
            ? { ...item, status: 'closed' }
            : item
        )
        return {
          data: {
            success: true,
            data: { trade_no: record.trade_no, status: 'closed' },
          },
        } as never
      }
      throw new Error(`unexpected url ${url}`)
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Close order' }))
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/user/bank-transfer/close',
        { trade_no: 'bank-close-history' },
        expect.objectContaining({ skipBusinessError: true })
      )
    )
    expect(await screen.findByText('Status: Closed')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Fill in payment info' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Close order' })
    ).not.toBeInTheDocument()
    expect(toast.success).toHaveBeenCalledWith('Order closed')
  })
})
