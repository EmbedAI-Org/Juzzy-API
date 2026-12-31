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
import { act, renderHook } from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { useAlipayPayment } from '../hooks/use-alipay-payment'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const originalLocation = window.location
const PAY_URL =
  'https://openapi-sandbox.dl.alipaydev.com/gateway.do?method=alipay.trade.page.pay'

function makePayWindow() {
  return {
    location: { replace: vi.fn(), href: '' },
    close: vi.fn(),
  }
}

function expectedPaymentUrl() {
  const url = new URL('/payment/alipay', 'https://merchant.example.com')
  url.searchParams.set('trade_no', 'order-1')
  url.hash = new URLSearchParams({ pay_url: PAY_URL }).toString()
  return url.toString()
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
})

afterEach(() => {
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: originalLocation,
  })
  vi.restoreAllMocks()
})

describe('useAlipayPayment', () => {
  it('opens a new tab synchronously and navigates it to the in-app QR page', async () => {
    const payWindow = makePayWindow()
    const open = vi
      .spyOn(window, 'open')
      .mockReturnValue(payWindow as unknown as Window)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-1',
          pay_url: PAY_URL,
          pay_money: '10.00',
        },
      },
    })
    const { result } = renderHook(() => useAlipayPayment())

    let started = false
    await act(async () => {
      started = await result.current.startAlipayPayment(10)
    })

    expect(started).toBe(true)
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(payWindow.location.replace).toHaveBeenCalledWith(
      expectedPaymentUrl()
    )
    expect(payWindow.close).not.toHaveBeenCalled()
    expect(window.location.href).toBe('')
    expect(post).toHaveBeenCalledWith(
      '/api/user/alipay/pay',
      { amount: 10, payment_method: 'alipay_direct' },
      expect.objectContaining({ skipBusinessError: true })
    )
  })

  it('falls back to the current tab when the new tab is blocked', async () => {
    vi.spyOn(window, 'open').mockReturnValue(null)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-1',
          pay_url: PAY_URL,
          pay_money: '10.00',
        },
      },
    })
    const { result } = renderHook(() => useAlipayPayment())

    await act(async () => {
      await result.current.startAlipayPayment(10)
    })

    expect(window.location.href).toBe(expectedPaymentUrl())
  })

  it('rejects non-Alipay URLs and closes the blank tab', async () => {
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          trade_no: 'order-1',
          pay_url: 'javascript:alert(1)',
          pay_money: '10.00',
        },
      },
    })
    const { result } = renderHook(() => useAlipayPayment())

    let started = true
    await act(async () => {
      started = await result.current.startAlipayPayment(1)
    })

    expect(started).toBe(false)
    expect(payWindow.close).toHaveBeenCalledTimes(1)
    expect(payWindow.location.replace).not.toHaveBeenCalled()
    expect(window.location.href).toBe('')
    expect(toast.error).toHaveBeenCalledTimes(1)
  })

  it('closes the blank tab when the payment request fails', async () => {
    const payWindow = makePayWindow()
    vi.spyOn(window, 'open').mockReturnValue(payWindow as unknown as Window)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { message: 'error', data: 'Failed to start payment' },
    })
    const { result } = renderHook(() => useAlipayPayment())

    let started = true
    await act(async () => {
      started = await result.current.startAlipayPayment(1)
    })

    expect(started).toBe(false)
    expect(payWindow.close).toHaveBeenCalledTimes(1)
    expect(window.location.href).toBe('')
  })
})
