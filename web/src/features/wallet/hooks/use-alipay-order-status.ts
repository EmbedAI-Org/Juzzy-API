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

import { getAlipayStatus, isApiSuccess } from '../api'

const POLL_INTERVAL_MS = 2000

export type AlipayOrderStatus = 'pending' | 'success' | 'expired' | 'failed'

/**
 * 轮询支付宝订单状态，直到订单进入成功、过期或失败状态。
 */
export function useAlipayOrderStatus(tradeNo: string): AlipayOrderStatus {
  const [status, setStatus] = useState<AlipayOrderStatus>('pending')

  useEffect(() => {
    if (!tradeNo) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    setStatus('pending')

    const poll = async () => {
      try {
        const response = await getAlipayStatus(tradeNo)
        if (cancelled) return
        if (isApiSuccess(response)) {
          const nextStatus = response.data?.status
          if (
            nextStatus === 'success' ||
            nextStatus === 'expired' ||
            nextStatus === 'failed'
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
  }, [tradeNo])

  return status
}
