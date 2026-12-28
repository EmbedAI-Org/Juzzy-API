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
import { Loader2 } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useAlipayOrderStatus } from '../hooks/use-alipay-order-status'

const AUTO_CLOSE_SECONDS = 10

interface AlipayPaymentResultProps {
  tradeNo: string
}

/**
 * 支付宝支付结果页：支付成功后倒计时 10 秒自动关闭标签页，无法关闭时跳回钱包页。
 */
export function AlipayPaymentResult(props: AlipayPaymentResultProps) {
  const { t } = useTranslation()
  const valid = Boolean(props.tradeNo)
  const status = useAlipayOrderStatus(valid ? props.tradeNo : '')
  const [seconds, setSeconds] = useState(AUTO_CLOSE_SECONDS)

  useEffect(() => {
    if (!valid || status !== 'success') return
    setSeconds(AUTO_CLOSE_SECONDS)
    window.opener?.postMessage(
      { type: 'alipay-payment-success' },
      window.location.origin
    )
  }, [status, valid])

  useEffect(() => {
    if (!valid || status !== 'success' || seconds <= 0) return
    const timer = setTimeout(() => {
      setSeconds((value) => value - 1)
    }, 1000)
    return () => clearTimeout(timer)
  }, [seconds, status, valid])

  useEffect(() => {
    if (!valid || status !== 'success' || seconds > 0) return
    window.close()
    const timer = setTimeout(() => {
      if (!window.closed) {
        window.location.assign('/wallet')
      }
    }, 300)
    return () => clearTimeout(timer)
  }, [seconds, status, valid])

  if (!valid) {
    return (
      <main className='flex min-h-dvh items-center justify-center p-4'>
        <div className='bg-card w-full max-w-sm rounded-xl border p-6 text-center shadow-sm'>
          <p className='font-medium'>{t('Invalid payment link')}</p>
          <Button
            className='mt-4'
            onClick={() => window.location.assign('/wallet')}
          >
            {t('Return to wallet')}
          </Button>
        </div>
      </main>
    )
  }

  let content: ReactNode
  if (status === 'pending') {
    content = (
      <div className='flex flex-col items-center gap-3'>
        <Loader2 className='h-6 w-6 animate-spin' />
        <p className='font-medium'>{t('Verifying payment result...')}</p>
      </div>
    )
  } else if (status === 'success') {
    content = (
      <div className='flex flex-col items-center gap-3'>
        <p className='text-lg font-semibold'>{t('Payment successful')}</p>
        <p className='text-muted-foreground text-sm'>
          {t('This window will close in {{seconds}} seconds.', { seconds })}
        </p>
        <Button
          className='mt-2'
          onClick={() => window.location.assign('/wallet')}
        >
          {t('Return to wallet now')}
        </Button>
      </div>
    )
  } else {
    let failureMessage = t('Payment failed')
    if (status === 'expired') {
      failureMessage = t('Order expired')
    }
    content = (
      <div className='flex flex-col items-center gap-3'>
        <p className='text-lg font-semibold'>{failureMessage}</p>
        <Button
          className='mt-2'
          onClick={() => window.location.assign('/wallet')}
        >
          {t('Return to wallet')}
        </Button>
      </div>
    )
  }

  return (
    <main className='flex min-h-dvh items-center justify-center p-4'>
      <div className='bg-card w-full max-w-sm rounded-xl border p-6 text-center shadow-sm'>
        {content}
      </div>
    </main>
  )
}
