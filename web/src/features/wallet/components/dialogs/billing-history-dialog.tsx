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
  Search,
  Copy,
  Check,
  ChevronLeft,
  ChevronRight,
  Loader2,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { RiskAcknowledgementDialog } from '@/components/risk-acknowledgement-dialog'
import { StatusBadge } from '@/components/status-badge'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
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
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { getSelf } from '@/lib/api'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatNumber, formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  closeBankTransferOrder,
  closeTopUp,
  isApiSuccess,
  resumeTopUp,
} from '../../api'
import { useBillingHistory } from '../../hooks/use-billing-history'
import { isAlipayCheckoutUrl, isWechatPayCodeUrl } from '../../lib'
import {
  calculateRefundQuota,
  getOrderDisplayStatus,
  getPaymentMethodName,
  formatTimestamp,
  isAlipayRefundable,
} from '../../lib/billing'
import type { TopupRecord } from '../../types'

interface BillingHistoryDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  refreshKey?: number
  onOpenBankTransfer?: (tradeNo: string) => void
  onWalletRefresh?: () => void
}

export function BillingHistoryDialog({
  open,
  onOpenChange,
  refreshKey = 0,
  onOpenBankTransfer,
  onWalletRefresh,
}: BillingHistoryDialogProps) {
  const { t } = useTranslation()
  const {
    records,
    total,
    page,
    pageSize,
    keyword,
    refundStatusFilter,
    loading,
    completing,
    applyingRefund,
    isAdmin,
    handlePageChange,
    handlePageSizeChange,
    handleSearch,
    handleRefundStatusFilterChange,
    handleCompleteOrder,
    handleApplyRefund,
    refresh,
  } = useBillingHistory({ open, refreshKey })

  const [confirmTradeNo, setConfirmTradeNo] = useState<string | null>(null)
  const [forceConfirmTradeNo, setForceConfirmTradeNo] = useState<string | null>(
    null
  )
  const [refundPreparingTradeNo, setRefundPreparingTradeNo] = useState<
    string | null
  >(null)
  const [refundConfirm, setRefundConfirm] = useState<{
    tradeNo: string
    money: number
    refundQuota: number
  } | null>(null)
  const [resumingTradeNo, setResumingTradeNo] = useState<string | null>(null)
  const [closingRecord, setClosingRecord] = useState<TopupRecord | null>(null)
  const [closing, setClosing] = useState(false)
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  const totalPages = Math.ceil(total / pageSize)

  const handleConfirmComplete = async () => {
    if (confirmTradeNo) {
      const success = await handleCompleteOrder(confirmTradeNo)
      if (success) {
        setConfirmTradeNo(null)
      }
    }
  }

  const handleConfirmForceComplete = async () => {
    if (forceConfirmTradeNo) {
      const success = await handleCompleteOrder(forceConfirmTradeNo, true)
      if (success) {
        setForceConfirmTradeNo(null)
      }
    }
  }

  const handleRequestRefund = async (record: TopupRecord) => {
    if (refundPreparingTradeNo || applyingRefund) return
    const refundQuota = calculateRefundQuota(
      record.amount,
      currencyConfig.quotaPerUnit
    )
    if (refundQuota === null) {
      toast.error(t('System quota configuration is invalid'))
      return
    }
    setRefundPreparingTradeNo(record.trade_no)
    try {
      const response = await getSelf()
      if (!response?.success || !response.data) {
        handleServerError(response, t('Failed to fetch latest balance'))
        return
      }
      const currentQuota = Number((response.data as { quota?: unknown }).quota)
      if (!Number.isFinite(currentQuota)) {
        toast.error(t('Failed to fetch latest balance'))
        return
      }
      if (currentQuota < refundQuota) {
        toast.error(
          t(
            'Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}',
            {
              current_balance: formatQuota(currentQuota),
              required_quota: formatQuota(refundQuota),
            }
          )
        )
        return
      }
      setRefundConfirm({
        tradeNo: record.trade_no,
        money: record.money,
        refundQuota,
      })
    } catch (error) {
      handleServerError(error, t('Failed to fetch latest balance'))
    } finally {
      setRefundPreparingTradeNo(null)
    }
  }

  const handleResumePayment = async (record: TopupRecord) => {
    if (resumingTradeNo || closing) return
    setResumingTradeNo(record.trade_no)
    // 同步打开空白标签页，避免异步恢复请求后被浏览器拦截弹窗。
    const payWindow = window.open('', '_blank')
    try {
      const response = await resumeTopUp({ trade_no: record.trade_no })
      if (isApiSuccess(response) && response.data) {
        const data = response.data
        if (data.status === 'pending') {
          const paymentMethod = data.payment_method || record.payment_method
          let paymentUrl: string | null = null
          if (paymentMethod === 'alipay_direct') {
            const payUrl = (data.pay_url ?? '').trim()
            if (isAlipayCheckoutUrl(payUrl)) {
              const url = new URL('/payment/alipay', window.location.origin)
              url.searchParams.set('trade_no', data.trade_no || record.trade_no)
              url.hash = new URLSearchParams({ pay_url: payUrl }).toString()
              paymentUrl = url.toString()
            }
          } else if (paymentMethod === 'wechat_direct') {
            const codeUrl = (data.code_url ?? '').trim()
            if (isWechatPayCodeUrl(codeUrl)) {
              const url = new URL('/payment/wechat', window.location.origin)
              url.searchParams.set('trade_no', data.trade_no || record.trade_no)
              const hashParams = new URLSearchParams({ code_url: codeUrl })
              if (
                typeof data.expires_at === 'number' &&
                Number.isFinite(data.expires_at)
              ) {
                hashParams.set('expires_at', String(data.expires_at))
              }
              url.hash = hashParams.toString()
              paymentUrl = url.toString()
            }
          }
          if (!paymentUrl) {
            payWindow?.close()
            toast.error(t('Invalid payment link'))
            await refresh()
            return
          }
          if (payWindow) {
            payWindow.location.replace(paymentUrl)
          } else {
            window.location.href = paymentUrl
          }
          return
        }
        payWindow?.close()
        if (data.status === 'success') {
          // 恢复接口确认已支付并完成入账，刷新钱包顶部余额。
          onWalletRefresh?.()
          toast.success(t('Payment successful'))
        } else if (data.status === 'expired') {
          toast.error(t('Order expired'))
        } else if (data.status === 'closed') {
          toast.error(t('Order closed'))
        } else if (data.status === 'failed') {
          toast.error(t('Payment failed'))
        } else {
          toast.error(t('Failed to resume payment'))
        }
        await refresh()
        return
      }
      payWindow?.close()
      handleServerError(response, t('Failed to resume payment'))
      await refresh()
    } catch (error) {
      payWindow?.close()
      handleServerError(error, t('Failed to resume payment'))
      await refresh()
    } finally {
      setResumingTradeNo(null)
    }
  }

  const handleConfirmClose = async () => {
    if (!closingRecord || closing) return
    setClosing(true)
    try {
      const response =
        closingRecord.payment_method === 'bank_transfer'
          ? await closeBankTransferOrder({ trade_no: closingRecord.trade_no })
          : await closeTopUp({ trade_no: closingRecord.trade_no })
      // 渠道可能已支付并由后端完成入账，关闭成功或失败响应后都刷新钱包余额。
      onWalletRefresh?.()
      if (isApiSuccess(response)) {
        toast.success(t('Order closed'))
        setClosingRecord(null)
        await refresh()
        return
      }
      handleServerError(response, t('Failed to close order'))
      await refresh()
    } catch (error) {
      handleServerError(error, t('Failed to close order'))
      await refresh()
    } finally {
      setClosing(false)
    }
  }

  const handleConfirmRefund = async () => {
    if (!refundConfirm) return
    const success = await handleApplyRefund(refundConfirm.tradeNo)
    if (success) {
      setRefundConfirm(null)
    }
  }

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={onOpenChange}
        title={t('Billing History')}
        description={t(
          'View your topup transaction records and payment history'
        )}
        contentClassName='flex max-h-(--dialog-available-height) flex-col max-sm:w-screen max-sm:max-w-none max-sm:rounded-none max-sm:p-4 sm:max-w-4xl'
        contentHeight='auto'
        bodyClassName='space-y-3'
      >
        <div className='min-h-0 space-y-3'>
          {/* Search and Filter Bar */}
          <div className='flex flex-wrap items-center gap-2'>
            <div className='relative min-w-[180px] flex-1'>
              <Search className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
              <Input
                placeholder={t('Search by order number...')}
                value={keyword}
                onChange={(e) => handleSearch(e.target.value)}
                className='h-9 pl-10'
              />
            </div>
            {!isAdmin && (
              <Select
                items={[
                  { value: 'all', label: t('All orders') },
                  { value: 'any', label: t('Refund orders') },
                ]}
                value={refundStatusFilter || 'all'}
                onValueChange={(value) => {
                  if (value === 'all') {
                    handleRefundStatusFilterChange('')
                  } else if (value === 'any') {
                    handleRefundStatusFilterChange('any')
                  }
                }}
              >
                <SelectTrigger
                  className='h-9 w-[140px]'
                  aria-label={t('Filter')}
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    <SelectItem value='all'>{t('All orders')}</SelectItem>
                    <SelectItem value='any'>{t('Refund orders')}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            )}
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

          {/* Records List */}
          <div className='max-h-[min(54vh,520px)] overflow-y-auto pr-1'>
            {loading && (
              <div className='space-y-3'>
                {['first', 'second', 'third', 'fourth', 'fifth'].map(
                  (placeholder) => (
                    <div
                      key={placeholder}
                      className='rounded-lg border p-3 sm:p-4'
                    >
                      <div className='flex items-start justify-between'>
                        <div className='flex-1 space-y-2'>
                          <Skeleton className='h-4 w-48' />
                          <Skeleton className='h-3 w-32' />
                        </div>
                        <Skeleton className='h-5 w-16' />
                      </div>
                      <div className='mt-3 grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4'>
                        <Skeleton className='h-3 w-full' />
                        <Skeleton className='h-3 w-full' />
                        <Skeleton className='h-3 w-full' />
                      </div>
                    </div>
                  )
                )}
              </div>
            )}
            {!loading && records.length === 0 && (
              <div className='text-muted-foreground flex min-h-40 flex-col items-center justify-center py-10 text-center'>
                <p className='text-sm font-medium'>
                  {t('No billing records found')}
                </p>
                <p className='mt-1 text-xs'>
                  {keyword || (!isAdmin && refundStatusFilter)
                    ? t('Try adjusting your search')
                    : t('Your transaction history will appear here')}
                </p>
              </div>
            )}
            {!loading && records.length > 0 && (
              <div className='space-y-3'>
                {records.map((record) => {
                  const orderStatus = getOrderDisplayStatus(record)
                  const canOperateBankTransfer =
                    record.payment_method === 'bank_transfer' &&
                    record.bank_transfer &&
                    ((record.status === 'pending' &&
                      record.bank_transfer.review_status === '') ||
                      (record.status === 'failed' &&
                        record.bank_transfer.review_status === 'rejected'))
                  return (
                    <div
                      key={record.id}
                      className='rounded-lg border p-3 sm:p-4'
                    >
                      {/* Header Row */}
                      <div className='flex items-start justify-between gap-2'>
                        <div className='flex-1 space-y-1'>
                          <div className='flex min-w-0 items-center gap-2'>
                            <code className='text-foreground truncate font-mono text-sm'>
                              {record.trade_no}
                            </code>
                            <Button
                              variant='ghost'
                              size='sm'
                              className='h-5 w-5 p-0'
                              onClick={() => copyToClipboard(record.trade_no)}
                            >
                              {copiedText === record.trade_no ? (
                                <Check className='h-3 w-3' />
                              ) : (
                                <Copy className='h-3 w-3' />
                              )}
                            </Button>
                            {isAdmin && record.user_id != null && (
                              <StatusBadge
                                label={`${t('User ID')}: ${record.user_id}`}
                                variant='neutral'
                                size='sm'
                                copyText={String(record.user_id)}
                              />
                            )}
                          </div>
                          <div className='text-muted-foreground text-xs'>
                            {formatTimestamp(record.create_time)}
                          </div>
                        </div>
                        <div className='flex flex-wrap items-center justify-end gap-2'>
                          <StatusBadge
                            label={t('Status: {{status}}', {
                              status: t(orderStatus.label),
                            })}
                            variant={orderStatus.variant}
                            showDot
                            copyable={false}
                          />
                        </div>
                      </div>

                      {/* Details Grid */}
                      <div className='mt-3 grid grid-cols-2 gap-3 sm:mt-4 sm:grid-cols-3 sm:gap-4'>
                        <div className='space-y-1'>
                          <Label className='text-muted-foreground text-xs'>
                            {t('Payment Method')}
                          </Label>
                          <div className='text-sm font-medium'>
                            {getPaymentMethodName(record.payment_method, t)}
                          </div>
                        </div>
                        <div className='space-y-1'>
                          <Label className='text-muted-foreground text-xs'>
                            {t('Amount')}
                          </Label>
                          <div className='text-sm font-semibold'>
                            {formatCurrencyFromUSD(record.amount, {
                              digitsLarge: 2,
                              digitsSmall: 2,
                              abbreviate: false,
                            })}
                          </div>
                        </div>
                        <div className='space-y-1'>
                          <Label className='text-muted-foreground text-xs'>
                            {t('Payment')}
                          </Label>
                          <div className='text-sm font-semibold text-red-600'>
                            {formatNumber(record.money)}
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

                      {isAdmin &&
                        record.refund_fail_reason &&
                        (record.refund_status === 'refunding' ||
                          record.refund_status === 'rejected') && (
                          <div className='border-destructive/30 bg-destructive/5 mt-3 rounded-md border p-3 text-sm'>
                            <span className='text-muted-foreground'>
                              {t('Refund failure reason')}:{' '}
                            </span>
                            <span>{record.refund_fail_reason}</span>
                          </div>
                        )}

                      {record.payment_method === 'bank_transfer' &&
                        record.bank_transfer && (
                          <div className='mt-3 space-y-2 text-sm'>
                            {record.bank_transfer.reject_reason && (
                              <div className='border-destructive/30 bg-destructive/5 rounded-md border p-3'>
                                <span className='text-muted-foreground'>
                                  {t('Reject Reason')}:{' '}
                                </span>
                                <span>
                                  {record.bank_transfer.reject_reason}
                                </span>
                              </div>
                            )}
                            <div className='text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs'>
                              {record.bank_transfer.submitted_at > 0 && (
                                <span>
                                  {t('Submitted at')}:{' '}
                                  {formatTimestamp(
                                    record.bank_transfer.submitted_at
                                  )}
                                </span>
                              )}
                              {record.bank_transfer.reviewed_at &&
                              record.bank_transfer.reviewed_at > 0 ? (
                                <span>
                                  {t('Reviewed at')}:{' '}
                                  {formatTimestamp(
                                    record.bank_transfer.reviewed_at
                                  )}
                                </span>
                              ) : null}
                            </div>
                          </div>
                        )}

                      {!isAdmin &&
                        canOperateBankTransfer &&
                        (onOpenBankTransfer ||
                          (record.status === 'pending' &&
                            record.bank_transfer?.review_status === '')) && (
                          <div className='mt-4 flex flex-wrap justify-end gap-2'>
                            {onOpenBankTransfer && (
                              <Button
                                size='sm'
                                variant='outline'
                                onClick={() => {
                                  onOpenChange(false)
                                  onOpenBankTransfer(record.trade_no)
                                }}
                              >
                                {record.bank_transfer?.review_status ===
                                'rejected'
                                  ? t('Resubmit payment info')
                                  : t('Fill in payment info')}
                              </Button>
                            )}
                            {record.status === 'pending' &&
                              record.bank_transfer?.review_status === '' && (
                                <Button
                                  size='sm'
                                  variant='outline'
                                  onClick={() => setClosingRecord(record)}
                                  disabled={closing}
                                >
                                  {t('Close order')}
                                </Button>
                              )}
                          </div>
                        )}

                      {!isAdmin &&
                        (record.payment_method === 'alipay_direct' ||
                          record.payment_method === 'wechat_direct') &&
                        record.status === 'pending' && (
                          <div className='mt-4 flex flex-wrap justify-end gap-2'>
                            <Button
                              size='sm'
                              variant='outline'
                              onClick={() => void handleResumePayment(record)}
                              disabled={!!resumingTradeNo || closing}
                            >
                              {resumingTradeNo === record.trade_no && (
                                <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                              )}
                              {t('Continue payment')}
                            </Button>
                            <Button
                              size='sm'
                              variant='outline'
                              onClick={() => setClosingRecord(record)}
                              disabled={!!resumingTradeNo || closing}
                            >
                              {t('Close order')}
                            </Button>
                          </div>
                        )}

                      {!isAdmin && isAlipayRefundable(record) && (
                        <div className='mt-4 flex justify-end'>
                          <Button
                            size='sm'
                            variant='outline'
                            onClick={() => void handleRequestRefund(record)}
                            disabled={
                              !!refundPreparingTradeNo || applyingRefund
                            }
                          >
                            {(refundPreparingTradeNo === record.trade_no ||
                              applyingRefund) && (
                              <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                            )}
                            {t('Apply for refund')}
                          </Button>
                        </div>
                      )}

                      {/* Admin Actions */}
                      {isAdmin &&
                        record.payment_method !== 'bank_transfer' &&
                        (record.status === 'pending' ||
                          (record.status === 'expired' &&
                            (record.payment_method === 'alipay_direct' ||
                              record.payment_method === 'wechat_direct'))) && (
                          <div className='mt-4 flex justify-end gap-2'>
                            <Button
                              size='sm'
                              variant='outline'
                              onClick={() => setConfirmTradeNo(record.trade_no)}
                              disabled={completing}
                            >
                              {t('Complete Order')}
                            </Button>
                            {record.payment_method === 'alipay_direct' && (
                              <Button
                                size='sm'
                                variant='destructive'
                                onClick={() =>
                                  setForceConfirmTradeNo(record.trade_no)
                                }
                                disabled={completing}
                              >
                                {t('Force Complete')}
                              </Button>
                            )}
                          </div>
                        )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>

          {/* Pagination */}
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
                  aria-label={t('Previous page')}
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
                  aria-label={t('Next page')}
                >
                  <ChevronRight className='h-4 w-4' />
                </Button>
              </div>
            </div>
          )}
        </div>
      </Dialog>

      {/* Confirm Complete Order Dialog */}
      <AlertDialog
        open={!!confirmTradeNo}
        onOpenChange={(open) => !open && setConfirmTradeNo(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Complete Order')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                'Are you sure you want to manually complete this order? The user will be credited with the corresponding quota.'
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={completing}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={handleConfirmComplete}
              disabled={completing}
            >
              {completing ? t('Processing...') : t('Confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Force Complete Order Dialog */}
      <RiskAcknowledgementDialog
        open={!!forceConfirmTradeNo}
        onOpenChange={(open) => {
          if (!open && !completing) setForceConfirmTradeNo(null)
        }}
        title={t('Force Complete Order')}
        description={t(
          'This action skips the Alipay payment verification and credits the user immediately. Only use it after confirming in the Alipay merchant console that the user has actually paid this order.'
        )}
        checklist={[
          t(
            'I confirmed in the Alipay merchant console that this order was paid in full and understand that force completion bypasses the automatic Alipay payment check.'
          ),
        ]}
        confirmText={
          completing ? t('Processing...') : t('Confirm Force Complete')
        }
        isLoading={completing}
        onConfirm={() => void handleConfirmForceComplete()}
      />

      <ConfirmDialog
        open={!!refundConfirm}
        onOpenChange={(open) => {
          if (!open && !applyingRefund) setRefundConfirm(null)
        }}
        title={t('Confirm Refund Request')}
        desc={
          refundConfirm ? (
            <div className='space-y-2'>
              <p>
                {t(
                  'You will receive a refund to your original payment account. The corresponding quota will be deducted from your balance.'
                )}
              </p>
              <div className='flex items-center justify-between gap-4'>
                <span>{t('Refund amount')}</span>
                <span className='font-semibold'>
                  {formatNumber(refundConfirm.money)}
                </span>
              </div>
              <div className='flex items-center justify-between gap-4'>
                <span>{t('Quota to Deduct')}</span>
                <span className='font-semibold'>
                  {formatQuota(refundConfirm.refundQuota)}
                </span>
              </div>
            </div>
          ) : (
            ''
          )
        }
        confirmText={t('Confirm Refund Request')}
        isLoading={applyingRefund}
        disabled={applyingRefund}
        handleConfirm={() => void handleConfirmRefund()}
      />

      <ConfirmDialog
        open={!!closingRecord}
        onOpenChange={(open) => {
          if (!open && !closing) setClosingRecord(null)
        }}
        title={t('Close order')}
        desc={
          <div className='space-y-2'>
            <p>
              {t(
                'Are you sure you want to close this order? You will not be able to continue paying it.'
              )}
            </p>
            {closingRecord && (
              <div className='flex items-center justify-between gap-4'>
                <span>{t('Order number')}</span>
                <span className='font-mono text-xs break-all'>
                  {closingRecord.trade_no}
                </span>
              </div>
            )}
          </div>
        }
        confirmText={t('Confirm')}
        destructive
        isLoading={closing}
        disabled={closing}
        handleConfirm={() => void handleConfirmClose()}
      />
    </>
  )
}
