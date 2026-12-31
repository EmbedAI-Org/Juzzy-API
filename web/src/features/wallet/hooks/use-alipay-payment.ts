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
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import { isApiSuccess, requestAlipayPayment } from '../api'
import { getPaymentErrorTranslation, isAlipayCheckoutUrl } from '../lib'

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
 * 支付宝电脑网站支付 Hook。
 *
 * 点击确认支付时先同步打开新标签页，接口成功后再跳转到站内二维码支付页，
 * 避免 await 之后 window.open 被浏览器拦截。
 */
export function useAlipayPayment() {
  const [processing, setProcessing] = useState(false)

  const startAlipayPayment = useCallback(
    async (topupAmount: number): Promise<boolean> => {
      setProcessing(true)
      const payWindow = window.open('', '_blank')
      try {
        const response = await requestAlipayPayment({
          amount: Math.floor(topupAmount),
          payment_method: 'alipay_direct',
        })
        if (
          isApiSuccess(response) &&
          response.data?.trade_no &&
          response.data?.pay_url
        ) {
          const payUrl = response.data.pay_url.trim()
          if (!isAlipayCheckoutUrl(payUrl)) {
            payWindow?.close()
            toast.error(i18next.t('Invalid payment redirect URL'))
            return false
          }
          const paymentUrl = new URL('/payment/alipay', window.location.origin)
          paymentUrl.searchParams.set('trade_no', response.data.trade_no)
          paymentUrl.hash = new URLSearchParams({
            pay_url: payUrl,
          }).toString()
          if (payWindow) {
            payWindow.location.replace(paymentUrl.toString())
          } else {
            window.location.href = paymentUrl.toString()
          }
          return true
        }
        payWindow?.close()
        handleServerError(response, undefined, {
          title:
            getPaymentErrorTranslation(response) ?? getErrorMessage(response),
        })
        return false
      } catch (error) {
        payWindow?.close()
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    []
  )

  return { processing, startAlipayPayment }
}
