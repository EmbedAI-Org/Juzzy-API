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
import { renderHook, act } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

const sseCalls: Array<{ url: string; options: unknown }> = []

vi.mock('sse.js', () => ({
  SSE: class MockSSE {
    readyState = 1
    constructor(url: string, options: unknown) {
      sseCalls.push({ url, options })
    }
    addEventListener() {}
    stream() {}
    close() {}
  },
}))

vi.mock('@/lib/api', () => ({
  getFreshAuthHeaders: vi.fn().mockResolvedValue({
    Authorization: 'Bearer test-token',
  }),
}))

import { useStreamRequest } from '../use-stream-request'

afterEach(() => {
  sseCalls.length = 0
  delete window.__TENANT_CODE__
  window.history.replaceState({}, '', '/')
  vi.clearAllMocks()
})

describe('useStreamRequest tenant path scoping', () => {
  it('prefixes /pg/chat/completions with the active tenant path on /supply01/playground', async () => {
    window.__TENANT_CODE__ = 'supply01'
    window.history.replaceState({}, '', '/supply01/playground')
    const { result } = renderHook(() => useStreamRequest())

    await act(async () => {
      await result.current.sendStreamRequest(
        {
          model: 'Coria3.6',
          messages: [{ role: 'user', content: 'hi' }],
          stream: true,
        },
        vi.fn(),
        vi.fn(),
        vi.fn()
      )
    })

    expect(sseCalls).toHaveLength(1)
    expect(sseCalls[0]?.url).toBe('/supply01/pg/chat/completions')
  })

  it('keeps /pg/chat/completions on platform root playground', async () => {
    window.history.replaceState({}, '', '/playground')
    const { result } = renderHook(() => useStreamRequest())

    await act(async () => {
      await result.current.sendStreamRequest(
        {
          model: 'Coria3.6',
          messages: [{ role: 'user', content: 'hi' }],
          stream: true,
        },
        vi.fn(),
        vi.fn(),
        vi.fn()
      )
    })

    expect(sseCalls).toHaveLength(1)
    expect(sseCalls[0]?.url).toBe('/pg/chat/completions')
  })
})
