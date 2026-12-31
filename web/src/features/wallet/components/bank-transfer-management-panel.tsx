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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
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
import { useDebounce } from '@/hooks/use-debounce'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  approveBankTransfer,
  getAdminBankTransferReceiptBlob,
  getBankTransferRequests,
  isApiSuccess,
  rejectBankTransfer,
} from '../api'
import { useBankTransferReceipt } from '../hooks/use-bank-transfer-receipt'
import { formatTimestamp } from '../lib/billing'
import type { BankTransferRequestRecord } from '../types'

type ReviewFilter = '' | 'pending' | 'approved' | 'rejected'

interface BankTransferManagementPanelProps {
  onChanged?: () => void
}

function bankTransferPayableAmount(record: BankTransferRequestRecord): number {
  const payableFen = record.bank_transfer?.pay_amount_fen
  return typeof payableFen === 'number' && payableFen > 0
    ? payableFen / 100
    : Number(record.money || 0)
}

function bankTransferReviewStatus(record: BankTransferRequestRecord) {
  if (record.status === 'closed') {
    return { label: 'Closed', variant: 'neutral' as const }
  }
  switch (record.bank_transfer?.review_status) {
    case 'approved':
      return { label: 'Approved', variant: 'success' as const }
    case 'rejected':
      return { label: 'Rejected', variant: 'danger' as const }
    case 'pending':
      return { label: 'Pending review', variant: 'info' as const }
    default:
      return { label: 'Pending submission', variant: 'warning' as const }
  }
}

export function BankTransferManagementPanel(
  props: BankTransferManagementPanelProps
) {
  const { t } = useTranslation()
  const [records, setRecords] = useState<BankTransferRequestRecord[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [keyword, setKeyword] = useState('')
  const debouncedKeyword = useDebounce(keyword)
  const [statusFilter, setStatusFilter] = useState<ReviewFilter>('')
  const [loading, setLoading] = useState(false)
  const [acting, setActing] = useState(false)
  const requestIdRef = useRef(0)
  const { loadingTradeNo: receiptLoadingTradeNo, openReceipt } =
    useBankTransferReceipt()

  const [approveRecord, setApproveRecord] =
    useState<BankTransferRequestRecord | null>(null)
  const [approveAmount, setApproveAmount] = useState('')
  const [approveBankTxnNo, setApproveBankTxnNo] = useState('')
  const [approveRemark, setApproveRemark] = useState('')
  const [rejectRecord, setRejectRecord] =
    useState<BankTransferRequestRecord | null>(null)
  const [rejectReason, setRejectReason] = useState('')

  const fetchRequests = useCallback(async () => {
    const requestId = ++requestIdRef.current
    setLoading(true)
    try {
      const response = await getBankTransferRequests(
        page,
        pageSize,
        debouncedKeyword,
        statusFilter
      )
      if (requestId !== requestIdRef.current) return
      if (isApiSuccess(response) && response.data) {
        setRecords(response.data.items || [])
        setTotal(response.data.total || 0)
      } else {
        handleServerError(response, t('Failed to load bank transfer requests'))
        setRecords([])
        setTotal(0)
      }
    } catch (error) {
      if (requestId !== requestIdRef.current) return
      handleServerError(error, t('Failed to load bank transfer requests'))
      setRecords([])
      setTotal(0)
    } finally {
      if (requestId === requestIdRef.current) {
        setLoading(false)
      }
    }
  }, [debouncedKeyword, page, pageSize, statusFilter, t])

  useEffect(() => {
    void fetchRequests()
  }, [fetchRequests])

  const totalPages = Math.ceil(total / pageSize)

  const openApproveDialog = (record: BankTransferRequestRecord) => {
    setApproveRecord(record)
    setApproveAmount(bankTransferPayableAmount(record).toFixed(2))
    setApproveBankTxnNo(record.bank_transfer?.bank_txn_no ?? '')
    setApproveRemark('')
  }

  const handleApprove = async () => {
    if (!approveRecord || acting) return
    if (!approveAmount.trim() || !approveBankTxnNo.trim()) return
    setActing(true)
    try {
      const response = await approveBankTransfer({
        trade_no: approveRecord.trade_no,
        received_amount: approveAmount.trim(),
        bank_txn_no: approveBankTxnNo.trim(),
        remark: approveRemark.trim(),
      })
      if (isApiSuccess(response)) {
        toast.success(t('Bank transfer payment approved'))
        setApproveRecord(null)
        await fetchRequests()
        props.onChanged?.()
        return
      }
      handleServerError(response, t('Failed to approve bank transfer'))
    } catch (error) {
      handleServerError(error, t('Failed to approve bank transfer'))
    } finally {
      setActing(false)
    }
  }

  const handleReject = async () => {
    if (!rejectRecord || acting) return
    const reason = rejectReason.trim()
    if (!reason) return
    setActing(true)
    try {
      const response = await rejectBankTransfer({
        trade_no: rejectRecord.trade_no,
        reason,
      })
      if (isApiSuccess(response)) {
        toast.success(t('Bank transfer payment rejected'))
        setRejectRecord(null)
        setRejectReason('')
        await fetchRequests()
        props.onChanged?.()
        return
      }
      handleServerError(response, t('Failed to reject bank transfer'))
    } catch (error) {
      handleServerError(error, t('Failed to reject bank transfer'))
    } finally {
      setActing(false)
    }
  }

  return (
    <div className='min-h-0 space-y-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <div className='relative min-w-[180px] flex-1'>
          <Search className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
          <Input
            placeholder={t(
              'Search by order number, username, email, payer company, or bank transaction number...'
            )}
            value={keyword}
            onChange={(event) => {
              setKeyword(event.target.value)
              setPage(1)
            }}
            className='h-9 pl-10'
          />
        </div>
        <Select
          items={[
            { value: 'all', label: t('All statuses') },
            { value: 'pending', label: t('Pending review') },
            { value: 'approved', label: t('Approved') },
            { value: 'rejected', label: t('Rejected') },
          ]}
          value={statusFilter || 'all'}
          onValueChange={(value) => {
            if (value === null) return
            setStatusFilter(value === 'all' ? '' : (value as ReviewFilter))
            setPage(1)
          }}
        >
          <SelectTrigger className='h-9 w-[140px]' aria-label={t('Status')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              <SelectItem value='all'>{t('All statuses')}</SelectItem>
              <SelectItem value='pending'>{t('Pending review')}</SelectItem>
              <SelectItem value='approved'>{t('Approved')}</SelectItem>
              <SelectItem value='rejected'>{t('Rejected')}</SelectItem>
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
          onValueChange={(value) => {
            if (value === null) return
            setPageSize(Number.parseInt(value))
            setPage(1)
          }}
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
                <Skeleton className='h-4 w-48' />
                <Skeleton className='mt-3 h-3 w-full' />
              </div>
            ))}
          </div>
        )}
        {!loading && records.length === 0 && (
          <div className='text-muted-foreground flex min-h-40 flex-col items-center justify-center py-10 text-center'>
            <p className='text-sm font-medium'>
              {t('No bank transfer requests found')}
            </p>
          </div>
        )}
        {!loading && records.length > 0 && (
          <div className='space-y-3'>
            {records.map((record) => {
              const status = bankTransferReviewStatus(record)
              const detail = record.bank_transfer
              const payable = bankTransferPayableAmount(record)
              return (
                <div key={record.id} className='rounded-lg border p-3 sm:p-4'>
                  <div className='flex flex-wrap items-start justify-between gap-2'>
                    <div className='min-w-0 flex-1 space-y-1'>
                      <div className='flex flex-wrap items-center gap-x-2 gap-y-1'>
                        <span className='text-muted-foreground text-xs'>
                          {t('Order number')}:
                        </span>
                        <code className='text-foreground truncate font-mono text-sm'>
                          {record.trade_no}
                        </code>
                      </div>
                      <div className='flex flex-wrap items-center gap-x-1 gap-y-1 text-sm'>
                        <span className='text-muted-foreground text-xs'>
                          {t('Transfer remark (to be filled by user)')}:
                        </span>
                        <span className='font-mono break-all'>
                          {record.trade_no}
                        </span>
                        <CopyButton
                          value={record.trade_no}
                          aria-label={t('Copy transfer remark')}
                        />
                      </div>
                      <div className='text-muted-foreground text-xs'>
                        {t('User')}: {record.username} ({t('User ID')}:{' '}
                        {record.user_id}) · {record.email || '-'}
                      </div>
                    </div>
                    <StatusBadge
                      label={t(status.label)}
                      variant={status.variant}
                      showDot
                      copyable={false}
                    />
                  </div>

                  <div className='mt-3 grid grid-cols-2 gap-3 text-sm sm:grid-cols-3'>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Payable amount')}
                      </div>
                      <div className='font-semibold'>
                        {formatNumber(payable)}
                      </div>
                    </div>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Payer company')}
                      </div>
                      <div>{detail?.payer_company || '-'}</div>
                    </div>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Payer bank')}
                      </div>
                      <div>{detail?.payer_bank || '-'}</div>
                    </div>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Bank transaction number')}
                      </div>
                      <div>{detail?.bank_txn_no || '-'}</div>
                    </div>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Invoice title')}
                      </div>
                      <div>{detail?.invoice_title || '-'}</div>
                    </div>
                    <div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Created at')}
                      </div>
                      <div>{formatTimestamp(record.create_time)}</div>
                    </div>
                  </div>

                  {detail?.reject_reason && (
                    <div className='border-destructive/30 bg-destructive/5 mt-3 rounded-md border p-3 text-sm'>
                      <span className='text-muted-foreground'>
                        {t('Reject Reason')}:{' '}
                      </span>
                      <span>{detail.reject_reason}</span>
                    </div>
                  )}

                  {detail?.review_remark && (
                    <div className='text-muted-foreground mt-2 text-xs'>
                      {t('Review remark (optional)')}: {detail.review_remark}
                    </div>
                  )}

                  <div className='mt-4 flex flex-wrap justify-end gap-2'>
                    {detail?.has_receipt && (
                      <Button
                        variant='outline'
                        size='sm'
                        onClick={() =>
                          void openReceipt({
                            tradeNo: record.trade_no,
                            filename:
                              detail.receipt_original_name ||
                              `receipt-${record.trade_no}`,
                            load: getAdminBankTransferReceiptBlob,
                          })
                        }
                        disabled={!!receiptLoadingTradeNo}
                      >
                        {receiptLoadingTradeNo === record.trade_no && (
                          <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                        )}
                        {t('View Receipt')}
                      </Button>
                    )}
                    {detail?.review_status === 'pending' && (
                      <>
                        <Button
                          size='sm'
                          onClick={() => openApproveDialog(record)}
                          disabled={acting}
                        >
                          {t('Approve')}
                        </Button>
                        <Button
                          size='sm'
                          variant='destructive'
                          onClick={() => {
                            setRejectReason('')
                            setRejectRecord(record)
                          }}
                          disabled={acting}
                        >
                          {t('Reject')}
                        </Button>
                      </>
                    )}
                  </div>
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
              onClick={() => setPage(page - 1)}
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
              onClick={() => setPage(page + 1)}
              disabled={page >= totalPages}
              className='h-8 w-8 p-0'
              aria-label={t('Next page')}
            >
              <ChevronRight className='h-4 w-4' />
            </Button>
          </div>
        </div>
      )}

      <Dialog
        open={!!approveRecord}
        onOpenChange={(open) => {
          if (!open && !acting) setApproveRecord(null)
        }}
        title={t('Approve Bank Transfer')}
        description={t(
          'Confirm the actual received amount and bank transaction number before crediting the user.'
        )}
        contentHeight='auto'
        contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
        bodyClassName='space-y-3'
        footer={
          <>
            <Button
              variant='outline'
              onClick={() => setApproveRecord(null)}
              disabled={acting}
            >
              {t('Cancel')}
            </Button>
            <Button
              onClick={() => void handleApprove()}
              disabled={
                acting || !approveAmount.trim() || !approveBankTxnNo.trim()
              }
            >
              {acting && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {t('Confirm')}
            </Button>
          </>
        }
      >
        <div className='space-y-3'>
          {approveRecord && (
            <div className='bg-muted/40 space-y-3 rounded-lg border p-3'>
              <div className='text-sm font-medium'>
                {t('Review information')}
              </div>
              <div className='space-y-1 text-xs'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Order number')}
                  </span>
                  <code className='font-mono break-all'>
                    {approveRecord.trade_no}
                  </code>
                </div>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Transfer remark (to be filled by user)')}
                  </span>
                  <span className='flex items-center gap-1 font-mono'>
                    <span className='break-all'>{approveRecord.trade_no}</span>
                    <CopyButton
                      value={approveRecord.trade_no}
                      aria-label={t('Copy transfer remark')}
                    />
                  </span>
                </div>
              </div>
              <div className='grid grid-cols-2 gap-2 text-xs'>
                <div>
                  <div className='text-muted-foreground'>{t('User')}</div>
                  <div className='break-all'>
                    {approveRecord.username} ({t('User ID')}:{' '}
                    {approveRecord.user_id})
                  </div>
                  {approveRecord.email && (
                    <div className='text-muted-foreground break-all'>
                      {approveRecord.email}
                    </div>
                  )}
                </div>
                <div>
                  <div className='text-muted-foreground'>
                    {t('Payer company')}
                  </div>
                  <div className='break-all'>
                    {approveRecord.bank_transfer?.payer_company || '-'}
                  </div>
                </div>
                <div>
                  <div className='text-muted-foreground'>{t('Payer bank')}</div>
                  <div className='break-all'>
                    {approveRecord.bank_transfer?.payer_bank || '-'}
                  </div>
                </div>
                <div>
                  <div className='text-muted-foreground'>
                    {t('Payable amount')}
                  </div>
                  <div className='font-semibold'>
                    {formatNumber(bankTransferPayableAmount(approveRecord))}
                  </div>
                </div>
                <div className='col-span-2'>
                  <div className='text-muted-foreground'>
                    {t('User-submitted bank transaction number')}
                  </div>
                  <div className='break-all'>
                    {approveRecord.bank_transfer?.bank_txn_no || '-'}
                  </div>
                </div>
              </div>
            </div>
          )}
          <div className='space-y-2'>
            <Label htmlFor='bank-approve-amount' required>
              {t('Actual received amount')}
            </Label>
            <Input
              id='bank-approve-amount'
              inputMode='decimal'
              value={approveAmount}
              onChange={(event) => setApproveAmount(event.target.value)}
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='bank-approve-txn' required>
              {t('Bank transaction number')}
            </Label>
            <Input
              id='bank-approve-txn'
              value={approveBankTxnNo}
              onChange={(event) => setApproveBankTxnNo(event.target.value)}
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='bank-approve-remark'>
              {t('Review remark (optional)')}
            </Label>
            <Textarea
              id='bank-approve-remark'
              rows={2}
              maxLength={255}
              value={approveRemark}
              onChange={(event) => setApproveRemark(event.target.value)}
            />
          </div>
        </div>
      </Dialog>

      <Dialog
        open={!!rejectRecord}
        onOpenChange={(open) => {
          if (!open && !acting) {
            setRejectRecord(null)
            setRejectReason('')
          }
        }}
        title={t('Reject Bank Transfer')}
        description={t(
          'Enter the reason for rejecting this bank transfer payment.'
        )}
        contentHeight='auto'
        contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
        bodyClassName='space-y-3'
        footer={
          <>
            <Button
              variant='outline'
              onClick={() => {
                setRejectRecord(null)
                setRejectReason('')
              }}
              disabled={acting}
            >
              {t('Cancel')}
            </Button>
            <Button
              variant='destructive'
              onClick={() => void handleReject()}
              disabled={acting || !rejectReason.trim()}
            >
              {acting && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {t('Confirm')}
            </Button>
          </>
        }
      >
        <div className='space-y-2'>
          <Label htmlFor='bank-reject-reason' required>
            {t('Reject Reason')}
          </Label>
          <Textarea
            id='bank-reject-reason'
            rows={4}
            maxLength={255}
            value={rejectReason}
            onChange={(event) => setRejectReason(event.target.value)}
          />
          <div className='text-muted-foreground text-right text-xs'>
            {rejectReason.length}/255
          </div>
        </div>
      </Dialog>
    </div>
  )
}
