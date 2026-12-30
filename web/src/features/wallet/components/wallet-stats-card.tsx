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
import {
  Activity,
  AlertTriangle,
  BarChart3,
  Gift,
  ShieldAlert,
  Ticket,
  WalletCards,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { IconBadge, type IconBadgeTone } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { formatQuota } from '@/lib/format'

import type { UserWalletData, WalletSummary } from '../types'

interface WalletStatsCardProps {
  user: UserWalletData | null
  summary?: WalletSummary | null
  loading?: boolean
}

export function WalletStatsCard(props: WalletStatsCardProps) {
  const { t } = useTranslation()
  if (props.loading) {
    return (
      <div className='grid grid-cols-3 divide-x rounded-lg border'>
        {['balance', 'usage', 'requests'].map((key) => (
          <div key={key} className='min-w-0 px-2.5 py-2.5 sm:px-5 sm:py-4'>
            <Skeleton className='h-3.5 w-full' />
            <Skeleton className='mt-2 h-6 w-full sm:h-7' />
            <Skeleton className='mt-1.5 hidden h-3.5 w-24 md:block' />
          </div>
        ))}
      </div>
    )
  }

  const summary = props.summary
  const outstandingDebt = summary?.outstanding_debt_quota ?? 0
  const stats: {
    label: string
    value: string
    description: string
    icon: typeof WalletCards
    tone: IconBadgeTone
  }[] = [
    {
      label: t('Current Balance'),
      value: formatQuota(summary?.quota ?? props.user?.quota ?? 0),
      description: t('Remaining quota'),
      icon: WalletCards,
      tone: 'success',
    },
    {
      label: t('Total Usage'),
      value: formatQuota(props.user?.used_quota ?? 0),
      description: t('Total consumed quota'),
      icon: BarChart3,
      tone: 'info',
    },
    {
      label: t('API Requests'),
      value: (props.user?.request_count ?? 0).toLocaleString(),
      description: t('Total requests made'),
      icon: Activity,
      tone: 'chart-4',
    },
  ]

  const sourceStats: {
    key: string
    label: string
    value: string
    icon: typeof WalletCards
    tone: IconBadgeTone
  }[] = [
    {
      key: 'customer_paid',
      label: t('Customer Paid Balance'),
      value: formatQuota(summary?.customer_paid_quota ?? 0),
      icon: WalletCards,
      tone: 'success',
    },
    {
      key: 'merchant_prepaid',
      label: t('Prepaid Redemption Balance'),
      value: formatQuota(summary?.merchant_prepaid_quota ?? 0),
      icon: Ticket,
      tone: 'info',
    },
    {
      key: 'manual_compensation',
      label: t('Manual Compensation Balance'),
      value: formatQuota(summary?.manual_compensation_quota ?? 0),
      icon: Gift,
      tone: 'warning',
    },
    {
      key: 'outstanding_debt',
      label: t('Outstanding Debt'),
      value: formatQuota(outstandingDebt),
      icon: AlertTriangle,
      tone: outstandingDebt > 0 ? 'destructive' : 'neutral',
    },
  ]

  return (
    <div className='space-y-3'>
      {summary?.frozen && (
        <Alert variant='destructive'>
          <ShieldAlert className='h-4 w-4' />
          <AlertTitle>{t('Wallet Frozen')}</AlertTitle>
          <AlertDescription>
            {summary.hold_reason
              ? t(
                  'New deductions are paused due to wallet reconciliation hold: {{reason}}',
                  { reason: summary.hold_reason }
                )
              : t(
                  'New deductions are paused pending reconciliation review. Paid top-ups and redemptions will be queued safely.'
                )}
          </AlertDescription>
        </Alert>
      )}

      {outstandingDebt > 0 && (
        <Alert>
          <AlertTriangle className='h-4 w-4' />
          <AlertTitle>{t('Outstanding Debt Notice')}</AlertTitle>
          <AlertDescription>
            {t(
              'You have {{amount}} in outstanding debt. New paid top-ups and prepaid redemptions will automatically offset debt first, and only the remainder will enter your wallet.',
              { amount: formatQuota(outstandingDebt) }
            )}
          </AlertDescription>
        </Alert>
      )}

      <div className='grid grid-cols-3 divide-x rounded-lg border'>
        {stats.map((item) => (
          <div
            key={item.label}
            className='min-w-0 px-2.5 py-2.5 sm:px-5 sm:py-4'
          >
            <div className='flex items-center gap-1.5 sm:gap-2.5'>
              <IconBadge tone={item.tone} size='stat'>
                <item.icon />
              </IconBadge>
              <div className='text-muted-foreground truncate text-[11px] font-medium tracking-wider uppercase sm:text-xs'>
                {item.label}
              </div>
            </div>

            <div className='text-foreground mt-1.5 font-mono text-sm font-bold tracking-tight break-all tabular-nums sm:mt-2.5 sm:text-2xl'>
              {item.value}
            </div>
            <div className='text-muted-foreground/60 mt-1 hidden text-xs md:block'>
              {item.description}
            </div>
          </div>
        ))}
      </div>

      {summary && (
        <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-4 sm:gap-3'>
          {sourceStats.map((item) => (
            <div
              key={item.key}
              className='rounded-lg border px-3 py-2.5 sm:px-4 sm:py-3'
            >
              <div className='flex items-center gap-2'>
                <IconBadge tone={item.tone} size='xs'>
                  <item.icon />
                </IconBadge>
                <span className='text-muted-foreground truncate text-xs font-medium'>
                  {item.label}
                </span>
              </div>
              <div className='text-foreground mt-1.5 font-mono text-base font-semibold tabular-nums'>
                {item.value}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
