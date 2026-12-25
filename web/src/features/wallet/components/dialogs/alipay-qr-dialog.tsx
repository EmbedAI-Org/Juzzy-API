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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import { getAlipayStatus, isApiSuccess } from '../../api'
import { formatCurrency } from '../../lib'
import type { AlipayQrSession } from '../../types'

const POLL_INTERVAL_MS = 3000
const ORDER_TIMEOUT_MS = 15 * 60 * 1000

type QrState = 'pending' | 'success' | 'expired' | 'failed'

interface AlipayQrDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  session: AlipayQrSession | null
  onSuccess: () => void
}

export function AlipayQrDialog({
  open,
  onOpenChange,
  session,
  onSuccess,
}: AlipayQrDialogProps) {
  const { t } = useTranslation()
  const [state, setState] = useState<QrState>('pending')

  useEffect(() => {
    if (!open || !session) return
    setState('pending')

    let cancelled = false
    let inFlight = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const startedAt = Date.now()

    const poll = async () => {
      if (cancelled || inFlight) return
      inFlight = true
      try {
        const response = await getAlipayStatus(session.tradeNo)
        if (cancelled) return
        if (isApiSuccess(response)) {
          const status = response.data?.status
          if (status === 'success') {
            setState('success')
            toast.success(t('Payment successful'))
            onSuccess()
            return
          }
          if (status === 'expired' || status === 'failed') {
            setState(status)
            return
          }
        }
      } catch {
        // Transient polling errors are ignored; the next tick retries.
      } finally {
        inFlight = false
      }
      if (cancelled) return
      if (Date.now() - startedAt >= ORDER_TIMEOUT_MS) {
        setState('expired')
        return
      }
      timer = setTimeout(poll, POLL_INTERVAL_MS)
    }

    void poll()
    return () => {
      cancelled = true
      if (timer) clearTimeout(timer)
    }
  }, [open, session, onSuccess, t])

  if (!session) return null

  const stateMessage =
    state === 'success'
      ? t('Payment successful')
      : state === 'failed'
        ? t('Payment failed')
        : t('Order expired')

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Alipay Payment')}
      description={t('Scan the QR code with Alipay to complete payment')}
      contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-[420px]'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <Button variant='outline' onClick={() => onOpenChange(false)}>
          {t('Close')}
        </Button>
      }
    >
      <div className='flex flex-col items-center gap-3 py-2'>
        {state === 'pending' ? (
          <>
            <div className='inline-flex rounded-xl bg-white p-3'>
              <QRCodeSVG
                value={session.qrCode}
                size={216}
                level='M'
                marginSize={0}
              />
            </div>
            <div className='text-center'>
              <div className='text-muted-foreground text-sm'>
                {t('Amount to pay:')}
              </div>
              <div className='text-2xl font-semibold'>
                {formatCurrency(Number(session.payMoney))}
              </div>
            </div>
            <div className='text-muted-foreground flex items-center gap-2 text-sm'>
              <Loader2 className='h-4 w-4 animate-spin' />
              {t('Waiting for payment...')}
            </div>
            <p className='text-muted-foreground max-w-full text-center text-xs break-all'>
              {t('Order number')}: {session.tradeNo}
            </p>
          </>
        ) : (
          <div className='flex flex-col items-center gap-2 py-8 text-center'>
            <p className='font-medium'>{stateMessage}</p>
            {state !== 'success' && (
              <p className='text-muted-foreground text-sm'>
                {t('Please close this dialog and try again.')}
              </p>
            )}
          </div>
        )}
      </div>
    </Dialog>
  )
}
