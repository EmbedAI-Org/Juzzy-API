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
import i18next from 'i18next'
import { useCallback, useState } from 'react'

import { handleServerError } from '@/lib/handle-server-error'

import { isApiSuccess, requestAlipayPayment } from '../api'
import { getPaymentErrorTranslation } from '../lib'
import type { AlipayQrSession } from '../types'

function getErrorMessage(response: {
  message?: string
  data?: unknown
}): string {
  if (typeof response.data === 'string' && response.data.trim()) {
    return response.data
  }
  if (response.message && response.message !== 'success') {
    return response.message
  }
  return i18next.t('Payment request failed')
}

/**
 * Hook for Alipay direct (当面付预下单) QR payment.
 *
 * Creates a pending top-up order and returns the QR session; the QR dialog
 * polls the status endpoint until the order is paid, expired or closed.
 */
export function useAlipayPayment() {
  const [processing, setProcessing] = useState(false)
  const [session, setSession] = useState<AlipayQrSession | null>(null)

  const startAlipayPayment = useCallback(
    async (topupAmount: number): Promise<boolean> => {
      setProcessing(true)
      try {
        const response = await requestAlipayPayment({
          amount: Math.floor(topupAmount),
          payment_method: 'alipay_direct',
        })
        if (
          isApiSuccess(response) &&
          response.data?.trade_no &&
          response.data?.qr_code
        ) {
          setSession({
            tradeNo: response.data.trade_no,
            qrCode: response.data.qr_code,
            payMoney: response.data.pay_money,
          })
          return true
        }
        handleServerError(response, undefined, {
          title:
            getPaymentErrorTranslation(response) ?? getErrorMessage(response),
        })
        return false
      } catch (error) {
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    []
  )

  const clearAlipaySession = useCallback(() => {
    setSession(null)
  }, [])

  return {
    processing,
    session,
    startAlipayPayment,
    clearAlipaySession,
  }
}
