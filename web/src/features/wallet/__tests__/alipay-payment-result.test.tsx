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
import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AlipayPaymentResult } from '../components/alipay-payment-result'

const originalLocation = window.location
const originalOpenerDescriptor = Object.getOwnPropertyDescriptor(
  window,
  'opener'
)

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

function statusResponse(
  status: 'pending' | 'success' | 'expired' | 'failed' | 'closed'
) {
  return {
    data: {
      success: true,
      data: { trade_no: 'order-1', status },
    },
  }
}

describe('AlipayPaymentResult', () => {
  it('shows success, closes after ten seconds and replaces the page with the wallet', async () => {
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
    expect(window.location.replace).toHaveBeenCalledWith('/wallet')
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('closes the payment tab and focuses the opener after the countdown', async () => {
    vi.useFakeTimers()
    const opener = mockOpener()
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('success'))
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    render(<AlipayPaymentResult tradeNo='order-1' />)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(opener.postMessage).toHaveBeenCalledWith(
      { type: 'alipay-payment-success' },
      'https://merchant.example.com'
    )

    for (let i = 0; i < 10; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000)
      })
    }
    expect(close).toHaveBeenCalled()
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()

    await act(async () => {
      await vi.advanceTimersByTimeAsync(300)
    })
    expect(opener.focus).toHaveBeenCalled()
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('returns to the opener from the success button without navigating', async () => {
    const opener = mockOpener()
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('success'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    expect(await screen.findByText('Payment successful')).toBeVisible()
    fireEvent.click(
      screen.getByRole('button', { name: 'Return to wallet now' })
    )

    expect(opener.focus).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalledTimes(1)
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('replaces the page with the wallet from the success button without an opener', async () => {
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('success'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    expect(await screen.findByText('Payment successful')).toBeVisible()
    fireEvent.click(
      screen.getByRole('button', { name: 'Return to wallet now' })
    )

    expect(window.location.replace).toHaveBeenCalledWith('/wallet')
    expect(window.location.assign).not.toHaveBeenCalled()
    expect(close).not.toHaveBeenCalled()
  })

  it('shows the expired state and returns to the existing wallet tab', async () => {
    const opener = mockOpener()
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('expired'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    expect(await screen.findByText('Order expired')).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(opener.focus).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalledTimes(1)
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('shows the closed state without continuing to poll', async () => {
    vi.useFakeTimers()
    const get = vi.spyOn(api, 'get').mockResolvedValue(statusResponse('closed'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(screen.getByText('Order closed')).toBeVisible()
    expect(get).toHaveBeenCalledTimes(1)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('returns to the wallet from a failed order without an opener', async () => {
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    vi.spyOn(api, 'get').mockResolvedValue(statusResponse('failed'))
    render(<AlipayPaymentResult tradeNo='order-1' />)

    expect(await screen.findByText('Payment failed')).toBeVisible()
    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(window.location.replace).toHaveBeenCalledWith('/wallet')
    expect(window.location.assign).not.toHaveBeenCalled()
    expect(close).not.toHaveBeenCalled()
  })

  it('shows an invalid link message and returns to the existing wallet tab', () => {
    const opener = mockOpener()
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    const request = vi.spyOn(api, 'get')
    render(<AlipayPaymentResult tradeNo='' />)

    expect(screen.getByText('Invalid payment link')).toBeVisible()
    expect(request).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(opener.focus).toHaveBeenCalledTimes(1)
    expect(close).toHaveBeenCalledTimes(1)
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(window.location.assign).not.toHaveBeenCalled()
  })

  it('treats a closed opener as no opener from an invalid link', () => {
    const opener = mockOpener(true)
    const close = vi.spyOn(window, 'close').mockImplementation(() => {})
    render(<AlipayPaymentResult tradeNo='' />)

    fireEvent.click(screen.getByRole('button', { name: 'Return to wallet' }))

    expect(opener.focus).not.toHaveBeenCalled()
    expect(close).not.toHaveBeenCalled()
    expect(window.location.replace).toHaveBeenCalledWith('/wallet')
    expect(window.location.assign).not.toHaveBeenCalled()
  })
})
