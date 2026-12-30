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
import { ArrowDownUp } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import { formatQuota, formatTimestampToDate } from '@/lib/format'

import type { WalletFundingLot, WalletLedgerItem } from '../types'

interface WalletLedgerCardProps {
  items: WalletLedgerItem[]
  lots?: WalletFundingLot[]
  total: number
  page: number
  pageSize: number
  loading?: boolean
  onPageChange: (page: number) => void
}

function getSourceTypeLabel(
  sourceType: string | undefined,
  t: (key: string) => string
): string {
  switch (sourceType) {
    case 'customer_paid':
      return t('Customer Paid')
    case 'merchant_prepaid':
      return t('Prepaid Redemption')
    case 'manual_compensation':
      return t('Manual Compensation')
    default:
      return sourceType || t('Wallet')
  }
}

function getActionTypeLabel(
  actionType: string | undefined,
  t: (key: string) => string
): string {
  switch (actionType) {
    case 'topup':
    case 'customer_paid':
      return t('Paid Top-Up')
    case 'redemption':
    case 'merchant_prepaid':
      return t('Prepaid Redemption')
    case 'manual_compensation':
    case 'compensation':
      return t('Manual Compensation')
    case 'debt_offset':
    case 'auto_repay':
    case 'repay':
      return t('Auto Debt Offset')
    case 'refund':
    case 'settle_refund':
    case 'payment_reversal':
      return t('Refund')
    case 'reserve':
    case 'settle_debit':
      return t('Usage Deduction')
    case 'writeoff':
      return t('Write-off')
    case 'repay_debt':
      return t('Auto Debt Offset')
    default:
      return actionType || t('Credit')
  }
}

export function WalletLedgerCard({
  items,
  lots = [],
  total,
  page,
  pageSize,
  loading,
  onPageChange,
}: WalletLedgerCardProps) {
  const { t } = useTranslation()
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const renderLedgerBody = () => {
    if (loading) {
      return (
        <div className='space-y-2'>
          {Array.from(
            { length: 4 },
            (_, index) => `ledger-skeleton-${index}`
          ).map((key) => (
            <Skeleton key={key} className='h-12 w-full' />
          ))}
        </div>
      )
    }

    if (items.length === 0) {
      return (
        <p className='text-muted-foreground py-4 text-center text-sm'>
          {t('No funding ledger entries yet')}
        </p>
      )
    }

    return (
      <div className='space-y-2'>
        <div className='overflow-x-auto rounded-md border'>
          <table className='w-full text-sm'>
            <thead>
              <tr className='bg-muted/40 text-muted-foreground border-b text-xs'>
                <th className='px-3 py-2 text-left font-medium'>{t('Type')}</th>
                <th className='px-3 py-2 text-left font-medium'>
                  {t('Source')}
                </th>
                <th className='px-3 py-2 text-right font-medium'>
                  {t('Credited')}
                </th>
                <th className='px-3 py-2 text-right font-medium'>
                  {t('Auto Debt Offset')}
                </th>
                <th className='px-3 py-2 text-right font-medium'>
                  {t('Wallet Net')}
                </th>
                <th className='px-3 py-2 text-left font-medium'>{t('Time')}</th>
              </tr>
            </thead>
            <tbody className='divide-y'>
              {items.map((entry) => {
                const quotaDelta = entry.quota_delta
                const credited =
                  entry.credited_quota ??
                  entry.amount_quota ??
                  entry.quota ??
                  (quotaDelta !== undefined ? Math.max(0, quotaDelta) : 0)
                const repaid = entry.repaid_quota ?? 0
                const walletNet =
                  entry.wallet_quota ??
                  quotaDelta ??
                  Math.max(0, credited - repaid)
                return (
                  <tr key={entry.id}>
                    <td className='px-3 py-2 font-medium'>
                      {getActionTypeLabel(entry.action_type, t)}
                    </td>
                    <td className='px-3 py-2'>
                      <Badge variant='outline'>
                        {getSourceTypeLabel(entry.source_type, t)}
                      </Badge>
                    </td>
                    <td className='px-3 py-2 text-right font-mono tabular-nums'>
                      {formatQuota(credited)}
                    </td>
                    <td className='px-3 py-2 text-right font-mono tabular-nums'>
                      {repaid > 0 ? formatQuota(repaid) : '—'}
                    </td>
                    <td className='px-3 py-2 text-right font-mono font-medium tabular-nums'>
                      {formatQuota(walletNet)}
                    </td>
                    <td className='text-muted-foreground px-3 py-2 text-xs'>
                      {entry.created_at
                        ? formatTimestampToDate(entry.created_at)
                        : '—'}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>

        {totalPages > 1 && (
          <div className='flex items-center justify-end gap-2'>
            <Button
              size='sm'
              variant='outline'
              disabled={page <= 1}
              onClick={() => onPageChange(page - 1)}
            >
              {t('Previous')}
            </Button>
            <span className='text-muted-foreground text-xs'>
              {page} / {totalPages}
            </span>
            <Button
              size='sm'
              variant='outline'
              disabled={page >= totalPages}
              onClick={() => onPageChange(page + 1)}
            >
              {t('Next')}
            </Button>
          </div>
        )}
      </div>
    )
  }

  return (
    <TitledCard
      title={t('Funding Ledger')}
      description={t(
        'Paid top-ups, prepaid redemptions, manual compensations, auto debt offsets, and credited wallet amounts'
      )}
      icon={<ArrowDownUp className='h-4 w-4' />}
      iconTone='info'
      disableHoverEffect
      contentClassName='space-y-4'
    >
      {lots.length > 0 && (
        <div className='space-y-2'>
          <div className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
            {t('Funding Lots')}
          </div>
          <div className='grid gap-2 sm:grid-cols-2 lg:grid-cols-3'>
            {lots.slice(0, 6).map((lot) => (
              <div
                key={lot.id}
                className='flex flex-col gap-1 rounded-md border px-3 py-2 text-xs'
              >
                <div className='flex items-center justify-between gap-2'>
                  <Badge variant='outline'>
                    {getSourceTypeLabel(lot.source_type, t)}
                  </Badge>
                  <span className='text-muted-foreground font-mono'>
                    #{lot.id}
                  </span>
                </div>
                <div className='flex items-center justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Remaining / Issued')}
                  </span>
                  <span className='font-mono font-medium tabular-nums'>
                    {formatQuota(lot.remaining_quota)} /{' '}
                    {formatQuota(lot.issued_quota)}
                  </span>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {renderLedgerBody()}
    </TitledCard>
  )
}
