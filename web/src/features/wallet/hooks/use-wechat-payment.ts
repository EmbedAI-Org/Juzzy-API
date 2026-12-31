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

import { isApiSuccess, requestWechatPayment } from '../api'
import { getPaymentErrorTranslation, isWechatPayCodeUrl } from '../lib'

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
 * 微信支付 Native 扫码支付 Hook。
 *
 * 点击确认支付时先同步打开新标签页，接口成功后再跳转到站内二维码支付页，
 * 避免 await 之后 window.open 被浏览器拦截。
 */
export function useWechatPayment() {
  const [processing, setProcessing] = useState(false)

  const startWechatPayment = useCallback(
    async (topupAmount: number): Promise<boolean> => {
      setProcessing(true)
      const payWindow = window.open('', '_blank')
      try {
        const response = await requestWechatPayment({
          amount: Math.floor(topupAmount),
          payment_method: 'wechat_direct',
        })
        if (
          isApiSuccess(response) &&
          response.data?.trade_no &&
          response.data?.code_url
        ) {
          const codeUrl = response.data.code_url.trim()
          if (!isWechatPayCodeUrl(codeUrl)) {
            payWindow?.close()
            toast.error(i18next.t('Invalid payment redirect URL'))
            return false
          }
          const paymentUrl = new URL('/payment/wechat', window.location.origin)
          paymentUrl.searchParams.set('trade_no', response.data.trade_no)
          paymentUrl.hash = new URLSearchParams({
            code_url: codeUrl,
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

  return { processing, startWechatPayment }
}
