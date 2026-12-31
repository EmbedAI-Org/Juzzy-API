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
import { QRCodeSVG } from 'qrcode.react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useWechatOrderStatus } from '../hooks/use-wechat-order-status'
import { isWechatPayCodeUrl, returnToWallet } from '../lib'

const DEFAULT_VALID_SECONDS = 15 * 60

interface WechatPaymentPageProps {
  tradeNo: string
  codeUrl: string
  expiresAt?: number
}

function normalizeExpiryMs(value: number | undefined): number | undefined {
  if (!value || !Number.isFinite(value)) return undefined
  return value < 1_000_000_000_000 ? value * 1000 : value
}

function formatRemaining(seconds: number): string {
  const safe = Math.max(0, seconds)
  const minutes = Math.floor(safe / 60)
  const rest = safe % 60
  return `${String(minutes).padStart(2, '0')}:${String(rest).padStart(2, '0')}`
}

/** 微信支付 Native 扫码支付页：展示 code_url 二维码、倒计时并轮询后端状态。 */
export function WechatPaymentPage(props: WechatPaymentPageProps) {
  const { t } = useTranslation()
  const valid = Boolean(props.tradeNo && isWechatPayCodeUrl(props.codeUrl))
  const { status, expiresAt } = useWechatOrderStatus(valid ? props.tradeNo : '')
  const initialExpiresAt = useMemo(
    () =>
      normalizeExpiryMs(props.expiresAt) ??
      Date.now() + DEFAULT_VALID_SECONDS * 1000,
    [props.expiresAt]
  )
  const [now, setNow] = useState(() => Date.now())
  const effectiveExpiresAt = normalizeExpiryMs(expiresAt) ?? initialExpiresAt
  const remainingSeconds = Math.max(
    0,
    Math.ceil((effectiveExpiresAt - now) / 1000)
  )

  useEffect(() => {
    if (!valid) return
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [valid])

  useEffect(() => {
    if (!valid) return
    if (
      status === 'success' ||
      status === 'expired' ||
      status === 'failed' ||
      status === 'closed' ||
      (status === 'pending' && remainingSeconds <= 0)
    ) {
      const resultUrl = new URL(
        '/payment/wechat-result',
        window.location.origin
      )
      resultUrl.searchParams.set('trade_no', props.tradeNo)
      window.location.replace(resultUrl.toString())
    }
  }, [props.tradeNo, remainingSeconds, status, valid])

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
        <h1 className='text-lg font-semibold'>{t('WeChat Pay')}</h1>
        <p className='text-muted-foreground mt-1 text-sm'>
          {t('Scan the QR code with WeChat Pay to complete payment')}
        </p>
        <div className='mt-4 flex justify-center'>
          <div className='max-w-full overflow-hidden rounded-xl border bg-white p-3'>
            <QRCodeSVG
              value={props.codeUrl}
              size={240}
              marginSize={2}
              title={t('WeChat Pay QR code')}
            />
          </div>
        </div>
        <div className='text-muted-foreground mt-4 flex items-center justify-center gap-2 text-sm'>
          <Loader2 className='h-4 w-4 animate-spin' />
          {t('Waiting for payment...')}
        </div>
        <p className='text-muted-foreground mt-2 text-xs'>
          {t('Expires in {{time}}', {
            time: formatRemaining(remainingSeconds),
          })}
        </p>
        <p className='text-muted-foreground mt-2 text-xs break-all'>
          {t('Order number')}: {props.tradeNo}
        </p>
      </div>
    </main>
  )
}
