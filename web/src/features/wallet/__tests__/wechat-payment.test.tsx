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
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { WechatPaymentPage } from '../components/wechat-payment-page'
import { WechatPaymentResult } from '../components/wechat-payment-result'
import { useWechatPayment } from '../hooks/use-wechat-payment'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const originalLocation = window.location
const originalOpenerDescriptor = Object.getOwnPropertyDescriptor(
  window,
  'opener'
)
const CODE_URL = 'weixin://wxpay/bizpayurl?pr=test'

function makePayWindow() {
  return { location: { replace: vi.fn(), href: '' }, close: vi.fn() }
}

function mockOpener(closed = false) {
  const opener = { closed, focus: vi.fn(), postMessage: vi.fn() }
  Object.defineProperty(window, 'opener', {
    configurable: true,
    writable: true,
    value: opener,
  })
  return opener
}

beforeEach(() => {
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
  Object.defineProperty(window, 'opener', {
    configurable: true,
    writable: true,
    value: null,
  })
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  if (originalOpenerDescriptor) {
    Object.defineProperty(window, 'opener', originalOpenerDescriptor)
  } else {
    Reflect.deleteProperty(window, 'opener')
  }
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: originalLocation,
  })
})

describe('useWechatPayment', () => {
  it('opens a new tab synchronously and navigates to the in-app QR page', async () => {
    const payWindow = makePayWindow()
    const open = vi
      .spyOn(window, 'open')
      .mockReturnValue(payWindow as unknown as Window)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: { trade_no: 'order-1', code_url: CODE_URL, pay_money: '10.00' },
      },
    })
    const { result } = renderHook(() => useWechatPayment())

    let started = false
    await act(async () => {
      started = await result.current.startWechatPayment(10)
    })
    const expected = new URL('/payment/wechat', 'https://merchant.example.com')
    expected.searchParams.set('trade_no', 'order-1')
    expected.hash = new URLSearchParams({ code_url: CODE_URL }).toString()
    expect(started).toBe(true)
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(payWindow.location.replace).toHaveBeenCalledWith(expected.toString())
    expect(post).toHaveBeenCalledWith(
      '/api/user/wechat/pay',
      { amount: 10, payment_method: 'wechat_direct' },
      expect.objectContaining({ skipBusinessError: true })
    )
  })

  it('rejects unsafe code URLs and closes the blank tab', async () => {
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-1',
          code_url: 'javascript:alert(1)',
          pay_money: '1.00',
        },
      },
    })
    const { result } = renderHook(() => useWechatPayment())
    let started = true
    await act(async () => {
      started = await result.current.startWechatPayment(1)
    })
    expect(started).toBe(false)
    expect(payWindow.close).toHaveBeenCalledTimes(1)
    expect(payWindow.location.replace).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalledTimes(1)
  })
})

describe('WechatPaymentPage', () => {
  it('renders a QR code and navigates to the result page after payment succeeds', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-1',
          status: 'success',
          expires_at: Math.floor(Date.now() / 1000) + 600,
        },
      },
    })
    render(
      <WechatPaymentPage
        tradeNo='order-1'
        codeUrl={CODE_URL}
        expiresAt={Math.floor(Date.now() / 1000) + 600}
      />
    )
    expect(
      screen.getByRole('img', { name: 'WeChat Pay QR code' })
    ).toBeVisible()
    expect(
      screen.getByText('Scan the QR code with WeChat Pay to complete payment')
    ).toBeVisible()
    expect(screen.getByText(/Expires in/)).toBeVisible()
    await waitFor(() =>
      expect(window.location.replace).toHaveBeenCalledWith(
        'https://merchant.example.com/payment/wechat-result?trade_no=order-1'
      )
    )
  })

  it('redirects to the result page when the order is closed', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-closed',
          status: 'closed',
          expires_at: Math.floor(Date.now() / 1000) + 600,
        },
      },
    })
    render(
      <WechatPaymentPage
        tradeNo='order-closed'
        codeUrl={CODE_URL}
        expiresAt={Math.floor(Date.now() / 1000) + 600}
      />
    )
    await waitFor(() =>
      expect(window.location.replace).toHaveBeenCalledWith(
        'https://merchant.example.com/payment/wechat-result?trade_no=order-closed'
      )
    )
  })

  it('shows an invalid link without polling when code_url is not a WeChat URL', () => {
    const request = vi.spyOn(api, 'get')
    render(
      <WechatPaymentPage
        tradeNo='order-1'
        codeUrl='https://evil.example.com/qr'
      />
    )
    expect(screen.getByText('Invalid payment link')).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })
})

describe('WechatPaymentResult', () => {
  it('posts a success message to the opener after payment succeeds', async () => {
    const opener = mockOpener()
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { trade_no: 'order-1', status: 'success' } },
    })
    render(<WechatPaymentResult tradeNo='order-1' />)
    expect(await screen.findByText('Payment successful')).toBeVisible()
    expect(opener.postMessage).toHaveBeenCalledWith(
      { type: 'wechat-payment-success' },
      'https://merchant.example.com'
    )
  })

  it('shows closed status from the backend', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { trade_no: 'order-1', status: 'closed' } },
    })
    render(<WechatPaymentResult tradeNo='order-1' />)
    expect(await screen.findByText('Order closed')).toBeVisible()
  })

  it('shows expired status from the backend', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { trade_no: 'order-1', status: 'expired' } },
    })
    render(<WechatPaymentResult tradeNo='order-1' />)
    expect(await screen.findByText('Order expired')).toBeVisible()
  })
})
