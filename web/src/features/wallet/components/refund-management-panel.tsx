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
import { ChevronLeft, ChevronRight, Loader2, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { RiskAcknowledgementDialog } from '@/components/risk-acknowledgement-dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { formatNumber, formatQuota } from '@/lib/format'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  useRefundManagement,
  type RefundStatusFilter,
} from '../hooks/use-refund-management'
import {
  calculateRefundQuota,
  formatTimestamp,
  getPaymentMethodName,
  getRefundStatusConfig,
} from '../lib/billing'

interface RefundManagementPanelProps {
  onChanged?: () => void
}

const REFUND_STATUS_OPTIONS: Array<{
  value: '' | Exclude<RefundStatusFilter, ''>
  label: string
}> = [
  { value: '', label: 'All statuses' },
  { value: 'pending', label: 'Refund pending' },
  { value: 'refunding', label: 'Refund processing' },
  { value: 'refunded', label: 'Refunded' },
  { value: 'rejected', label: 'Refund rejected' },
]

function isRefundStatusValue(
  value: string
): value is Exclude<RefundStatusFilter, ''> {
  return (
    value === 'pending' ||
    value === 'refunding' ||
    value === 'refunded' ||
    value === 'rejected'
  )
}

export function RefundManagementPanel(props: RefundManagementPanelProps) {
  const { t } = useTranslation()
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const {
    records,
    total,
    page,
    pageSize,
    keyword,
    statusFilter,
    loading,
    actingTradeNo,
    handlePageChange,
    handlePageSizeChange,
    handleSearch,
    handleStatusFilterChange,
    handleApprove,
    handleReject,
  } = useRefundManagement({ onChanged: props.onChanged })

  const [approveTradeNo, setApproveTradeNo] = useState<string | null>(null)
  const [forceTradeNo, setForceTradeNo] = useState<string | null>(null)
  const [rejectTradeNo, setRejectTradeNo] = useState<string | null>(null)
  const [rejectReason, setRejectReason] = useState('')

  const totalPages = Math.ceil(total / pageSize)
  const isActing = actingTradeNo !== null

  const handleConfirmApprove = async () => {
    if (!approveTradeNo) return
    await handleApprove(approveTradeNo, false)
    setApproveTradeNo(null)
  }

  const handleConfirmForce = async () => {
    if (!forceTradeNo) return
    const success = await handleApprove(forceTradeNo, true)
    if (success) setForceTradeNo(null)
  }

  const handleConfirmReject = async () => {
    if (!rejectTradeNo) return
    const reason = rejectReason.trim()
    if (!reason) return
    const success = await handleReject(rejectTradeNo, reason)
    if (success) {
      setRejectTradeNo(null)
      setRejectReason('')
    }
  }

  return (
    <div className='min-h-0 space-y-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <div className='relative min-w-[180px] flex-1'>
          <Search className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
          <Input
            placeholder={t('Search by order number, username, or email...')}
            value={keyword}
            onChange={(event) => handleSearch(event.target.value)}
            className='h-9 pl-10'
          />
        </div>
        <Select
          items={REFUND_STATUS_OPTIONS.map((option) => ({
            value: option.value || 'all',
            label: t(option.label),
          }))}
          value={statusFilter || 'all'}
          onValueChange={(value) => {
            if (value === null) return
            if (value === 'all') {
              handleStatusFilterChange('')
              return
            }
            if (isRefundStatusValue(value)) {
              handleStatusFilterChange(value)
            }
          }}
        >
          <SelectTrigger className='h-9 w-[140px]'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {REFUND_STATUS_OPTIONS.map((option) => (
                <SelectItem
                  key={option.value || 'all'}
                  value={option.value || 'all'}
                >
                  {t(option.label)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          items={[
            { value: '10', label: t('10 / page') },
            { value: '20', label: t('20 / page') },
            { value: '50', label: t('50 / page') },
            { value: '100', label: t('100 / page') },
          ]}
          value={pageSize.toString()}
          onValueChange={(value) =>
            value !== null && handlePageSizeChange(Number.parseInt(value))
          }
        >
          <SelectTrigger className='h-9 w-[92px] sm:w-32'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              <SelectItem value='10'>{t('10 / page')}</SelectItem>
              <SelectItem value='20'>{t('20 / page')}</SelectItem>
              <SelectItem value='50'>{t('50 / page')}</SelectItem>
              <SelectItem value='100'>{t('100 / page')}</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      <div className='max-h-[min(54vh,520px)] overflow-y-auto pr-1'>
        {loading && (
          <div className='space-y-3'>
            {['first', 'second', 'third'].map((placeholder) => (
              <div key={placeholder} className='rounded-lg border p-3 sm:p-4'>
                <div className='flex items-start justify-between'>
                  <div className='flex-1 space-y-2'>
                    <Skeleton className='h-4 w-48' />
                    <Skeleton className='h-3 w-32' />
                  </div>
                  <Skeleton className='h-5 w-20' />
                </div>
                <div className='mt-3 grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4'>
                  <Skeleton className='h-3 w-full' />
                  <Skeleton className='h-3 w-full' />
                  <Skeleton className='h-3 w-full' />
                </div>
              </div>
            ))}
          </div>
        )}
        {!loading && records.length === 0 && (
          <div className='text-muted-foreground flex min-h-40 flex-col items-center justify-center py-10 text-center'>
            <p className='text-sm font-medium'>
              {t('No refund requests found')}
            </p>
            <p className='mt-1 text-xs'>
              {keyword || statusFilter
                ? t('Try adjusting your search')
                : t('Refund requests will appear here')}
            </p>
          </div>
        )}
        {!loading && records.length > 0 && (
          <div className='space-y-3'>
            {records.map((record) => {
              const refundConfig = getRefundStatusConfig(record.refund_status)
              const refundQuota = calculateRefundQuota(
                record.amount,
                currencyConfig.quotaPerUnit
              )
              const rowActing = actingTradeNo === record.trade_no
              return (
                <div key={record.id} className='rounded-lg border p-3 sm:p-4'>
                  <div className='flex flex-wrap items-start justify-between gap-2'>
                    <div className='min-w-0 flex-1 space-y-1'>
                      <code className='text-foreground block truncate font-mono text-sm'>
                        {record.trade_no}
                      </code>
                      <div className='text-muted-foreground text-xs'>
                        {t('User')}: {record.username} ({t('User ID')}:{' '}
                        {record.user_id}) · {record.email || '-'}
                      </div>
                    </div>
                    {refundConfig && (
                      <StatusBadge
                        label={t(refundConfig.label)}
                        variant={refundConfig.variant}
                        showDot
                        copyable={false}
                      />
                    )}
                  </div>

                  <div className='mt-3 grid grid-cols-2 gap-3 sm:mt-4 sm:grid-cols-3 sm:gap-4'>
                    <div className='space-y-1'>
                      <Label className='text-muted-foreground text-xs'>
                        {t('Current Balance')}
                      </Label>
                      <div className='text-sm font-medium'>
                        {formatQuota(record.user_quota)}
                      </div>
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-muted-foreground text-xs'>
                        {t('Payment')}
                      </Label>
                      <div className='text-sm font-semibold'>
                        {formatNumber(record.money)}
                      </div>
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-muted-foreground text-xs'>
                        {t('Quota to Deduct')}
                      </Label>
                      <div className='text-sm font-semibold'>
                        {refundQuota === null ? '-' : formatQuota(refundQuota)}
                      </div>
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-muted-foreground text-xs'>
                        {t('Application Time')}
                      </Label>
                      <div className='text-sm'>
                        {record.refund_apply_time
                          ? formatTimestamp(record.refund_apply_time)
                          : '-'}
                      </div>
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-muted-foreground text-xs'>
                        {t('Payment Method')}
                      </Label>
                      <div className='text-sm'>
                        {getPaymentMethodName(record.payment_method, t)}
                      </div>
                    </div>
                  </div>

                  {record.refund_status === 'rejected' &&
                    record.refund_reject_reason && (
                      <div className='border-destructive/30 bg-destructive/5 mt-3 rounded-md border p-3 text-sm'>
                        <span className='text-muted-foreground'>
                          {t('Reject Reason')}:{' '}
                        </span>
                        <span>{record.refund_reject_reason}</span>
                      </div>
                    )}

                  {record.refund_fail_reason &&
                    (record.refund_status === 'refunding' ||
                      record.refund_status === 'rejected') && (
                      <div className='border-destructive/30 bg-destructive/5 mt-3 rounded-md border p-3 text-sm'>
                        <span className='text-muted-foreground'>
                          {t('Refund failure reason')}:{' '}
                        </span>
                        <span>{record.refund_fail_reason}</span>
                      </div>
                    )}

                  {record.refund_no && (
                    <div className='text-muted-foreground mt-2 text-xs break-all'>
                      {t('Refund number')}: {record.refund_no}
                    </div>
                  )}

                  {record.refund_status === 'pending' && (
                    <div className='mt-4 flex flex-wrap justify-end gap-2'>
                      <Button
                        size='sm'
                        onClick={() => setApproveTradeNo(record.trade_no)}
                        disabled={isActing}
                      >
                        {t('Approve Refund')}
                      </Button>
                      <Button
                        size='sm'
                        variant='destructive'
                        onClick={() => setForceTradeNo(record.trade_no)}
                        disabled={isActing}
                      >
                        {t('Force Refund')}
                      </Button>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={() => {
                          setRejectReason('')
                          setRejectTradeNo(record.trade_no)
                        }}
                        disabled={isActing}
                      >
                        {t('Reject Refund')}
                      </Button>
                    </div>
                  )}

                  {record.refund_status === 'refunding' && (
                    <div className='mt-4 flex justify-end'>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={() =>
                          void handleApprove(record.trade_no, false)
                        }
                        disabled={isActing}
                      >
                        {rowActing && (
                          <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                        )}
                        {t('Query / Retry Refund')}
                      </Button>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </div>

      {!loading && records.length > 0 && (
        <div className='flex flex-col items-center gap-3 border-t pt-4 sm:flex-row sm:items-center sm:justify-between'>
          <div className='text-muted-foreground text-xs sm:text-sm'>
            {t('Showing')} {(page - 1) * pageSize + 1}-
            {Math.min(page * pageSize, total)} {t('of')} {total}
          </div>
          <div className='flex items-center gap-2'>
            <Button
              variant='outline'
              size='sm'
              onClick={() => handlePageChange(page - 1)}
              disabled={page <= 1}
              className='h-8 w-8 p-0'
            >
              <ChevronLeft className='h-4 w-4' />
            </Button>
            <div className='text-muted-foreground flex items-center gap-1 text-sm'>
              <span className='font-medium'>{page}</span>
              <span>/</span>
              <span>{totalPages}</span>
            </div>
            <Button
              variant='outline'
              size='sm'
              onClick={() => handlePageChange(page + 1)}
              disabled={page >= totalPages}
              className='h-8 w-8 p-0'
            >
              <ChevronRight className='h-4 w-4' />
            </Button>
          </div>
        </div>
      )}

      <ConfirmDialog
        open={!!approveTradeNo}
        onOpenChange={(open) => {
          if (!open && !isActing) setApproveTradeNo(null)
        }}
        title={t('Confirm Approve Refund')}
        desc={
          <div className='space-y-2'>
            <p>
              {t(
                'Approve this refund request? The corresponding quota will be deducted from the user balance and refunded through the original payment channel.'
              )}
            </p>
            <p className='font-mono text-xs'>{approveTradeNo}</p>
          </div>
        }
        confirmText={t('Confirm')}
        isLoading={isActing}
        disabled={isActing}
        handleConfirm={() => void handleConfirmApprove()}
      />

      <RiskAcknowledgementDialog
        open={!!forceTradeNo}
        onOpenChange={(open) => {
          if (!open && !isActing) setForceTradeNo(null)
        }}
        title={t('Force Refund Confirmation')}
        description={t(
          'Force refund skips the balance check. The user quota will be deducted in full and may become negative.'
        )}
        checklist={[
          t(
            'I understand that force refund skips the balance check and may make the user quota negative.'
          ),
        ]}
        confirmText={t('Confirm Force Refund')}
        isLoading={isActing}
        onConfirm={() => void handleConfirmForce()}
      />

      <Dialog
        open={!!rejectTradeNo}
        onOpenChange={(open) => {
          if (!open && !isActing) {
            setRejectTradeNo(null)
            setRejectReason('')
          }
        }}
        title={t('Reject Refund Request')}
        description={t('Enter the reason for rejecting this refund request.')}
        contentHeight='auto'
        contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
        bodyClassName='space-y-3'
        footer={
          <>
            <Button
              variant='outline'
              onClick={() => {
                setRejectTradeNo(null)
                setRejectReason('')
              }}
              disabled={isActing}
            >
              {t('Cancel')}
            </Button>
            <Button
              variant='destructive'
              onClick={() => void handleConfirmReject()}
              disabled={isActing || !rejectReason.trim()}
            >
              {isActing && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {t('Confirm')}
            </Button>
          </>
        }
      >
        <div className='space-y-2'>
          <Label htmlFor='refund-reject-reason' required>
            {t('Reject Reason')}
          </Label>
          <Textarea
            id='refund-reject-reason'
            value={rejectReason}
            onChange={(event) => setRejectReason(event.target.value)}
            placeholder={t('Enter rejection reason')}
            maxLength={255}
            rows={4}
          />
          <div className='text-muted-foreground text-right text-xs'>
            {rejectReason.length}/255
          </div>
        </div>
      </Dialog>
    </div>
  )
}
