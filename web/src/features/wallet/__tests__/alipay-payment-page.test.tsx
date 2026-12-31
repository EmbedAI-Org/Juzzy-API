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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AlipayPaymentPage } from '../components/alipay-payment-page'

const originalLocation = window.location
const originalOpenerDescriptor = Object.getOwnPropertyDescriptor(
  window,
  'opener'
)
const PAY_URL =
  'https://openapi-sandbox.dl.alipaydev.com/gateway.do?method=alipay.trade.page.pay'

function mockOpener(closed = false) {
  const opener = {
    closed,
    focus: vi.fn(),
    postMessage: vi.fn(),
  }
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

describe('AlipayPaymentPage', () => {
  it('embeds the signed Alipay URL and navigates to the result page after success', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { trade_no: 'order-1', status: 'success' },
      },
    })
    render(<AlipayPaymentPage tradeNo='order-1' payUrl={PAY_URL} />)

    const iframe = screen.getByTitle('Alipay Payment')
    expect(iframe).toHaveAttribute('src', PAY_URL)
    expect(iframe).toHaveAttribute('width', '280')
    expect(iframe).toHaveAttribute('height', '280')
    expect(iframe).toHaveAttribute('scrolling', 'no')
    await waitFor(() =>
      expect(window.location.replace).toHaveBeenCalledWith(
        'https://merchant.example.com/payment/alipay-result?trade_no=order-1'
      )
    )
  })

  it('redirects to the result page when the order is closed', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { trade_no: 'order-closed', status: 'closed' },
      },
    })
    render(<AlipayPaymentPage tradeNo='order-closed' payUrl={PAY_URL} />)
    await waitFor(() =>
      expect(window.location.replace).toHaveBeenCalledWith(
        'https://merchant.example.com/payment/alipay-result?trade_no=order-closed'
      )
    )
  })

  it('shows an invalid link message when the pay URL is not an Alipay gateway', async () => {
    const request = vi.spyOn(api, 'get')
    render(
      <AlipayPaymentPage
        tradeNo='order-1'
        payUrl='https://evil.example.com/pay'
      />
    )

    expect(screen.getByText('Invalid payment link')).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })

  it('returns to the opener from an invalid link without navigating', () => {
    const opener = mockOpener()
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    render(
      <AlipayPaymentPage
        tradeNo='order-1'
        payUrl='https://evil.example.com/pay'
      />
    )

    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(opener.focus).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalledTimes(1)
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('replaces the page with the wallet from an invalid link without an opener', () => {
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    render(
      <AlipayPaymentPage
        tradeNo='order-1'
        payUrl='https://evil.example.com/pay'
      />
    )

    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(window.location.replace).toHaveBeenCalledWith('/wallet')
    expect(window.location.assign).not.toHaveBeenCalled()
    expect(close).not.toHaveBeenCalled()
  })
})
