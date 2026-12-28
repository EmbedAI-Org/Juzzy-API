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
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AlipayPaymentResult } from '../components/alipay-payment-result'

const originalLocation = window.location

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
  vi.useRealTimers()
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: originalLocation,
  })
  vi.restoreAllMocks()
})

function statusResponse(status: 'pending' | 'success' | 'expired' | 'failed') {
  return {
    data: {
      success: true,
      data: { trade_no: 'order-1', status },
    },
  }
}

describe('AlipayPaymentResult', () => {
  it('shows success, closes after ten seconds and falls back to the wallet', async () => {
    vi.useFakeTimers()
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('success'))
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    render(<AlipayPaymentResult tradeNo='order-1' />)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(screen.getByText('Payment successful')).toBeVisible()

    for (let i = 0; i < 10; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000)
      })
    }
    expect(close).toHaveBeenCalledTimes(1)
    expect(window.location.assign).not.toHaveBeenCalled()

    await act(async () => {
      await vi.advanceTimersByTimeAsync(300)
    })
    expect(window.location.assign).toHaveBeenCalledWith('/wallet')
  })

  it('shows the expired state with a return button', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('expired'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    expect(await screen.findByText('Order expired')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Return to wallet' })
    ).toBeVisible()
  })

  it('shows an invalid link message without a trade number', () => {
    const request = vi.spyOn(api, 'get')
    render(<AlipayPaymentResult tradeNo='' />)

    expect(screen.getByText('Invalid payment link')).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })
})
