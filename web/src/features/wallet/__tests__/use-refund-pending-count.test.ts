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
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { useRefundPendingCount } from '@/features/wallet/hooks/use-refund-pending-count'
import { api } from '@/lib/api'

afterEach(() => vi.restoreAllMocks())

it('loads and refreshes the pending refund count for admins', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: true, data: 3 },
    } as never)
    .mockResolvedValueOnce({
      data: { success: true, data: 5 },
    } as never)

  const { result } = renderHook(() => useRefundPendingCount(true))
  await waitFor(() => expect(result.current.pendingRefundCount).toBe(3))
  expect(get).toHaveBeenCalledWith('/api/user/topup/refund/pending_count')

  await act(() => result.current.refreshPendingRefundCount())
  expect(result.current.pendingRefundCount).toBe(5)
})

it('does not request the pending count when disabled', async () => {
  const get = vi.spyOn(api, 'get')
  const { result } = renderHook(() => useRefundPendingCount(false))

  await act(() => result.current.refreshPendingRefundCount())
  expect(result.current.pendingRefundCount).toBe(0)
  expect(get).not.toHaveBeenCalled()
})
