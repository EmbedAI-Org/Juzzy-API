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
/* eslint-disable react/iframe-missing-sandbox -- 支付宝收银台 iframe 需要同源 Cookie 才能加载二维码 */
import { Loader2 } from 'lucide-react'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useAlipayOrderStatus } from '../hooks/use-alipay-order-status'
import { isAlipayCheckoutUrl, returnToWallet } from '../lib'

interface AlipayPaymentPageProps {
  tradeNo: string
  payUrl: string
}

/**
 * 支付宝电脑网站支付二维码页。
 * 使用 qr_pay_mode=4 前置模式在 iframe 中只显示二维码，并轮询后端确认支付结果。
 */
export function AlipayPaymentPage(props: AlipayPaymentPageProps) {
  const { t } = useTranslation()
  const valid = Boolean(props.tradeNo && isAlipayCheckoutUrl(props.payUrl))
  const status = useAlipayOrderStatus(valid ? props.tradeNo : '')

  useEffect(() => {
    if (!valid) return
    if (
      status === 'success' ||
      status === 'expired' ||
      status === 'failed' ||
      status === 'closed'
    ) {
      const resultUrl = new URL(
        '/payment/alipay-result',
        window.location.origin
      )
      resultUrl.searchParams.set('trade_no', props.tradeNo)
      window.location.replace(resultUrl.toString())
    }
  }, [props.tradeNo, status, valid])

  if (!valid) {
    return (
      <main className='flex min-h-dvh items-center justify-center p-4'>
        <div className='bg-card w-full max-w-sm rounded-xl border p-6 text-center shadow-sm'>
          <p className='font-medium'>{t('Invalid payment link')}</p>
          <Button className='mt-4' onClick={returnToWallet}>
            {t('Return to wallet')}
          </Button>
        </div>
      </main>
    )
  }

  return (
    <main className='flex min-h-dvh items-center justify-center p-4'>
      <div className='bg-card w-full max-w-[420px] rounded-xl border p-6 text-center shadow-sm'>
        <h1 className='text-lg font-semibold'>{t('Alipay Payment')}</h1>
        <p className='text-muted-foreground mt-1 text-sm'>
          {t('Scan the QR code with Alipay to complete payment')}
        </p>
        <div className='mt-4 flex justify-center'>
          {/* 支付宝前置模式二维码为 280×280，iframe 使用相同尺寸并禁用滚动条，外层留白对称居中。 */}
          <div className='max-w-full overflow-hidden rounded-xl border bg-white p-3'>
            <iframe
              src={props.payUrl}
              title={t('Alipay Payment')}
              width={280}
              height={280}
              scrolling='no'
              sandbox='allow-same-origin allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox'
              className='block h-[280px] w-[280px] max-w-none border-0'
            />
          </div>
        </div>
        <div className='text-muted-foreground mt-4 flex items-center justify-center gap-2 text-sm'>
          <Loader2 className='h-4 w-4 animate-spin' />
          {t('Waiting for payment...')}
        </div>
        <p className='text-muted-foreground mt-2 text-xs break-all'>
          {t('Order number')}: {props.tradeNo}
        </p>
      </div>
    </main>
  )
}
