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
import { useEffect, useState } from 'react'

import { isApiSuccess } from '../api'
import type { ApiResponse } from '../types'

const POLL_INTERVAL_MS = 2000

export type DirectOrderStatus =
  | 'pending'
  | 'success'
  | 'expired'
  | 'failed'
  | 'closed'

export interface DirectOrderStatusResult {
  status: DirectOrderStatus
  expiresAt?: number
}

type DirectStatusResponse = ApiResponse<{
  status?: string
  expires_at?: number
}>

type DirectStatusFetcher = (tradeNo: string) => Promise<DirectStatusResponse>

/** 轮询直连支付订单状态，成功、关闭、过期或失败后停止轮询。 */
export function useDirectOrderStatus(
  tradeNo: string,
  fetchStatus: DirectStatusFetcher
): DirectOrderStatusResult {
  const [status, setStatus] = useState<DirectOrderStatus>('pending')
  const [expiresAt, setExpiresAt] = useState<number | undefined>(undefined)

  useEffect(() => {
    if (!tradeNo) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    setStatus('pending')
    setExpiresAt(undefined)

    const poll = async () => {
      try {
        const response = await fetchStatus(tradeNo)
        if (cancelled) return
        if (isApiSuccess(response)) {
          const nextStatus = response.data?.status
          const nextExpiresAt = response.data?.expires_at
          if (
            typeof nextExpiresAt === 'number' &&
            Number.isFinite(nextExpiresAt)
          ) {
            setExpiresAt(nextExpiresAt)
          }
          if (
            nextStatus === 'success' ||
            nextStatus === 'expired' ||
            nextStatus === 'failed' ||
            nextStatus === 'closed'
          ) {
            setStatus(nextStatus)
            return
          }
        }
      } catch {
        // 单次查询失败时忽略，下一轮继续重试。
      }
      if (!cancelled) {
        timer = setTimeout(poll, POLL_INTERVAL_MS)
      }
    }

    void poll()
    return () => {
      cancelled = true
      if (timer) clearTimeout(timer)
    }
  }, [fetchStatus, tradeNo])

  return { status, expiresAt }
}
