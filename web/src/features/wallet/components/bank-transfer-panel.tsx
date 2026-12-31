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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { handleServerError } from '@/lib/handle-server-error'

import {
  closeBankTransferOrder,
  getBankTransferOrder,
  getBankTransferReceiptBlob,
  isApiSuccess,
  requestBankTransferPayment,
  submitBankTransferOrder,
} from '../api'
import { DEFAULT_MIN_TOPUP } from '../constants'
import { useBankTransferReceipt } from '../hooks/use-bank-transfer-receipt'
import {
  formatCurrency,
  getBankTransferIneligibleMessageKey,
  getBankTransferResponseError,
} from '../lib'
import { formatTimestamp } from '../lib/billing'
import type { BankTransferOrder, TopupInfo } from '../types'

const BANK_TRANSFER_RECEIPT_MAX_BYTES = 5 * 1024 * 1024
const BANK_TRANSFER_RECEIPT_TYPES = new Set([
  'image/jpeg',
  'image/png',
  'application/pdf',
])

interface BankTransferPanelProps {
  topupInfo: TopupInfo | null
  localAmount: string
  onAmountChange: (value: string) => void
  topupAmount: number
  paymentAmount: number
  calculating: boolean
  tradeNo?: string | null
}

export function BankTransferPanel(props: BankTransferPanelProps) {
  const { t } = useTranslation()
  const [order, setOrder] = useState<BankTransferOrder | null>(null)
  const [orderLoading, setOrderLoading] = useState(false)
  const [orderError, setOrderError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [closing, setClosing] = useState(false)
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false)
  const [payerCompany, setPayerCompany] = useState('')
  const [payerBank, setPayerBank] = useState('')
  const [bankTxnNo, setBankTxnNo] = useState('')
  const [invoiceTitle, setInvoiceTitle] = useState('')
  const [taxNo, setTaxNo] = useState('')
  const [invoiceEmail, setInvoiceEmail] = useState('')
  const [receiptFile, setReceiptFile] = useState<File | null>(null)
  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const { loadingTradeNo: receiptLoadingTradeNo, openReceipt } =
    useBankTransferReceipt()

  const fillForm = (next: BankTransferOrder | null) => {
    setPayerCompany(next?.payer_company ?? '')
    setPayerBank(next?.payer_bank ?? '')
    setBankTxnNo(next?.bank_txn_no ?? '')
    setInvoiceTitle(next?.invoice_title ?? '')
    setTaxNo(next?.tax_no ?? '')
    setInvoiceEmail(next?.invoice_email ?? '')
    setReceiptFile(null)
    if (fileInputRef.current) {
      fileInputRef.current.value = ''
    }
  }

  useEffect(() => {
    let cancelled = false
    setOrderError(null)
    if (!props.tradeNo) {
      setOrder(null)
      setOrderLoading(false)
      fillForm(null)
      return () => {
        cancelled = true
      }
    }
    setOrderLoading(true)
    void getBankTransferOrder(props.tradeNo)
      .then((response) => {
        if (cancelled) return
        if (isApiSuccess(response) && response.data) {
          setOrder(response.data)
          fillForm(response.data)
        } else {
          setOrder(null)
          setOrderError(
            getBankTransferResponseError(
              response,
              t('Failed to load bank transfer order')
            )
          )
        }
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setOrder(null)
        setOrderError(
          error instanceof Error && error.message
            ? error.message
            : t('Failed to load bank transfer order')
        )
      })
      .finally(() => {
        if (!cancelled) setOrderLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [props.tradeNo, t])

  // 资格与原因完全由后端返回，未来接入企业实名认证时只需调整后端
  // getBankTransferEligibility 与 reason code，前端无需修改判断逻辑。
  const eligible = props.topupInfo?.bank_transfer_eligible !== false
  const ineligibleReason = props.topupInfo?.bank_transfer_ineligible_reason
  const eligibilityMessageKey =
    getBankTransferIneligibleMessageKey(ineligibleReason)
  const bankMinTopup =
    props.topupInfo?.bank_transfer_min_topup || DEFAULT_MIN_TOPUP

  const handleCreateOrder = async () => {
    if (creating || props.calculating) return
    if (props.topupAmount < bankMinTopup || props.topupAmount <= 0) {
      toast.error(
        t('Top-up amount cannot be less than {{min}}', {
          min: bankMinTopup,
        })
      )
      return
    }
    setCreating(true)
    try {
      const response = await requestBankTransferPayment({
        amount: props.topupAmount,
        payment_method: 'bank_transfer',
      })
      if (isApiSuccess(response) && response.data) {
        setOrder(response.data)
        setOrderError(null)
        fillForm(response.data)
        return
      }
      toast.error(
        getBankTransferResponseError(response, t('Failed to create order'))
      )
    } catch (error) {
      handleServerError(error, t('Failed to create order'))
    } finally {
      setCreating(false)
    }
  }

  const handleSubmit = async () => {
    if (!order || submitting) return
    if (!payerCompany.trim()) {
      toast.error(t('Payer company is required'))
      return
    }
    if (!receiptFile) {
      toast.error(t('Payment receipt is required'))
      return
    }
    if (
      receiptFile.size > BANK_TRANSFER_RECEIPT_MAX_BYTES ||
      (receiptFile.type && !BANK_TRANSFER_RECEIPT_TYPES.has(receiptFile.type))
    ) {
      toast.error(
        t('Payment receipt must be a JPEG, PNG, or PDF file up to 5MB')
      )
      return
    }
    const formData = new FormData()
    formData.append('trade_no', order.trade_no)
    formData.append('payer_company', payerCompany.trim())
    formData.append('payer_bank', payerBank.trim())
    formData.append('bank_txn_no', bankTxnNo.trim())
    formData.append('invoice_title', invoiceTitle.trim())
    formData.append('tax_no', taxNo.trim())
    formData.append('invoice_email', invoiceEmail.trim())
    formData.append('receipt', receiptFile)
    setSubmitting(true)
    try {
      const response = await submitBankTransferOrder(formData)
      if (isApiSuccess(response) && response.data) {
        setOrder(response.data)
        fillForm(response.data)
        toast.success(t('Bank transfer payment information submitted'))
        return
      }
      toast.error(
        getBankTransferResponseError(
          response,
          t('Failed to submit bank transfer payment information')
        )
      )
    } catch (error) {
      handleServerError(
        error,
        t('Failed to submit bank transfer payment information')
      )
    } finally {
      setSubmitting(false)
    }
  }

  const handleCloseOrder = async () => {
    if (!order || closing) return
    setClosing(true)
    try {
      const response = await closeBankTransferOrder({
        trade_no: order.trade_no,
      })
      if (isApiSuccess(response) && response.data) {
        setOrder((prev) =>
          prev
            ? {
                ...prev,
                status: response.data?.status ?? 'closed',
                can_submit: false,
              }
            : prev
        )
        setCloseConfirmOpen(false)
        toast.success(t('Order closed'))
        return
      }
      handleServerError(response, t('Failed to close order'))
    } catch (error) {
      handleServerError(error, t('Failed to close order'))
    } finally {
      setClosing(false)
    }
  }

  let inactiveOrderMessage = ''
  if (order) {
    if (order.status === 'closed') {
      inactiveOrderMessage = t('Order closed')
    } else if (order.review_status === 'pending') {
      inactiveOrderMessage = t(
        'Order is under review and cannot be resubmitted'
      )
    } else if (order.status === 'success') {
      inactiveOrderMessage = t('Payment successful')
    } else {
      inactiveOrderMessage = t(
        'Bank transfer order cannot be submitted in its current status'
      )
    }
  }

  if (!eligible) {
    return (
      <Alert>
        <AlertDescription>{t(eligibilityMessageKey)}</AlertDescription>
      </Alert>
    )
  }

  if (orderLoading) {
    return (
      <div className='space-y-3'>
        <Skeleton className='h-4 w-48' />
        <Skeleton className='h-20 w-full' />
      </div>
    )
  }

  if (orderError) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>{orderError}</AlertDescription>
      </Alert>
    )
  }

  return (
    <div className='space-y-4'>
      {!order && (
        <div className='space-y-2.5 sm:space-y-3'>
          <Label
            htmlFor='bank-transfer-amount'
            className='text-muted-foreground text-xs font-medium tracking-wider uppercase'
          >
            {t('Custom Amount')}
          </Label>
          <div className='flex flex-wrap items-center gap-2'>
            <Input
              id='bank-transfer-amount'
              type='number'
              value={props.localAmount}
              onChange={(event) => props.onAmountChange(event.target.value)}
              min={bankMinTopup}
              placeholder={t('Minimum {{amount}}', { amount: bankMinTopup })}
              className='h-9 w-full text-base sm:h-10 sm:w-52 sm:text-lg'
            />
            <div className='bg-muted/30 flex min-h-9 w-full items-center justify-between gap-2 rounded-md border px-3 sm:min-h-10 sm:w-48'>
              <span className='text-muted-foreground truncate text-xs'>
                {t('Amount to pay:')}
              </span>
              {props.calculating ? (
                <Skeleton className='h-5 w-16' />
              ) : (
                <span className='text-sm font-semibold'>
                  {formatCurrency(props.paymentAmount)}
                </span>
              )}
            </div>
          </div>
          <Button
            type='button'
            onClick={() => void handleCreateOrder()}
            disabled={
              creating ||
              props.calculating ||
              props.topupAmount < bankMinTopup ||
              props.topupAmount <= 0
            }
          >
            {creating && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
            {creating ? t('Generating...') : t('Generate Transfer Order')}
          </Button>
        </div>
      )}

      {order && (
        <div className='space-y-4'>
          <div className='space-y-3 rounded-lg border p-3 sm:p-4'>
            <div className='text-sm font-medium'>
              {t('Transfer Information')}
            </div>
            <div className='grid gap-3 text-sm sm:grid-cols-2'>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Receiving account name')}
                </div>
                <div className='font-medium'>{order.receiver.account_name}</div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Bank name')}
                </div>
                <div className='font-medium'>{order.receiver.bank_name}</div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Receiving account number')}
                </div>
                <div className='flex items-center gap-1 font-mono font-medium'>
                  <span className='break-all'>
                    {order.receiver.account_number}
                  </span>
                  <CopyButton
                    value={order.receiver.account_number}
                    aria-label={t('Copy receiving account number')}
                  />
                </div>
              </div>
              {order.receiver.bank_code && (
                <div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Bank code')}
                  </div>
                  <div className='font-mono font-medium'>
                    {order.receiver.bank_code}
                  </div>
                </div>
              )}
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Payable amount')}
                </div>
                <div className='font-semibold'>
                  {formatCurrency(order.pay_money)}
                </div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Transfer remark')}
                </div>
                <div className='flex items-center gap-1 font-mono font-medium'>
                  <span className='break-all'>{order.trade_no}</span>
                  <CopyButton
                    value={order.trade_no}
                    aria-label={t('Copy transfer remark')}
                  />
                </div>
              </div>
            </div>
            {order.instructions && (
              <div className='text-muted-foreground text-xs'>
                {t('Transfer instructions')}: {order.instructions}
              </div>
            )}
            <div className='text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs'>
              <span>
                {t('Created at')}: {formatTimestamp(order.create_time)}
              </span>
              {order.submitted_at ? (
                <span>
                  {t('Submitted at')}: {formatTimestamp(order.submitted_at)}
                </span>
              ) : null}
              {order.reviewed_at ? (
                <span>
                  {t('Reviewed at')}: {formatTimestamp(order.reviewed_at)}
                </span>
              ) : null}
            </div>
          </div>

          {order.reject_reason && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Reject Reason')}: {order.reject_reason}
              </AlertDescription>
            </Alert>
          )}

          {order.can_submit ? (
            <div className='space-y-3'>
              <div className='text-sm font-medium'>
                {t('Payment Information')}
              </div>
              <div className='grid gap-4 md:grid-cols-2'>
                <div className='space-y-2'>
                  <Label htmlFor='bank-payer-company' required>
                    {t('Payer company')}
                  </Label>
                  <Input
                    id='bank-payer-company'
                    value={payerCompany}
                    onChange={(event) => setPayerCompany(event.target.value)}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='bank-payer-bank'>{t('Payer bank')}</Label>
                  <Input
                    id='bank-payer-bank'
                    value={payerBank}
                    onChange={(event) => setPayerBank(event.target.value)}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='bank-txn-no'>
                    {t('Bank transaction number')}
                  </Label>
                  <Input
                    id='bank-txn-no'
                    value={bankTxnNo}
                    onChange={(event) => setBankTxnNo(event.target.value)}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='bank-invoice-title'>
                    {t('Invoice title')}
                  </Label>
                  <Input
                    id='bank-invoice-title'
                    value={invoiceTitle}
                    onChange={(event) => setInvoiceTitle(event.target.value)}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='bank-tax-no'>{t('Tax number')}</Label>
                  <Input
                    id='bank-tax-no'
                    value={taxNo}
                    onChange={(event) => setTaxNo(event.target.value)}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='bank-invoice-email'>
                    {t('Invoice email')}
                  </Label>
                  <Input
                    id='bank-invoice-email'
                    type='email'
                    value={invoiceEmail}
                    onChange={(event) => setInvoiceEmail(event.target.value)}
                  />
                </div>
              </div>
              <div className='space-y-2'>
                <Label htmlFor='bank-receipt' required>
                  {t('Payment receipt')}
                </Label>
                <Input
                  ref={fileInputRef}
                  id='bank-receipt'
                  type='file'
                  accept='image/jpeg,image/png,application/pdf'
                  onChange={(event) =>
                    setReceiptFile(event.target.files?.[0] ?? null)
                  }
                />
                <p className='text-muted-foreground text-xs'>
                  {t('JPEG, PNG, or PDF, max 5MB')}
                </p>
                {order.has_receipt && order.receipt_original_name ? (
                  <div className='flex flex-wrap items-center gap-2'>
                    <p className='text-muted-foreground text-xs'>
                      {t('Current receipt: {{name}}', {
                        name: order.receipt_original_name,
                      })}
                    </p>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() =>
                        void openReceipt({
                          tradeNo: order.trade_no,
                          filename: order.receipt_original_name,
                          load: getBankTransferReceiptBlob,
                        })
                      }
                      disabled={!!receiptLoadingTradeNo}
                    >
                      {receiptLoadingTradeNo === order.trade_no && (
                        <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                      )}
                      {t('View Receipt')}
                    </Button>
                  </div>
                ) : null}
              </div>
              <div className='flex flex-wrap items-center gap-2'>
                <Button
                  type='button'
                  onClick={() => void handleSubmit()}
                  disabled={submitting || closing}
                >
                  {submitting && (
                    <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                  )}
                  {submitting ? t('Submitting...') : t('Submit for review')}
                </Button>
                {order.status === 'pending' && order.review_status === '' && (
                  <Button
                    type='button'
                    variant='outline'
                    onClick={() => setCloseConfirmOpen(true)}
                    disabled={submitting || closing}
                  >
                    {closing && (
                      <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                    )}
                    {t('Close order')}
                  </Button>
                )}
              </div>
            </div>
          ) : (
            <Alert>
              <AlertDescription>{inactiveOrderMessage}</AlertDescription>
            </Alert>
          )}
        </div>
      )}

      <ConfirmDialog
        open={closeConfirmOpen}
        onOpenChange={(open) => {
          if (!open && !closing) setCloseConfirmOpen(false)
        }}
        title={t('Close order')}
        desc={t(
          'Are you sure you want to close this order? You will not be able to continue paying it.'
        )}
        confirmText={t('Confirm')}
        destructive
        isLoading={closing}
        disabled={closing}
        handleConfirm={() => void handleCloseOrder()}
      />
    </div>
  )
}
