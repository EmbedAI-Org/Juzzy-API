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
import { api } from '@/lib/api'
import { createServerError } from '@/lib/server-error-message'

import type {
  RedemptionRequest,
  PaymentRequest,
  AmountRequest,
  AffiliateTransferRequest,
  ApiResponse,
  TopupInfoResponse,
  RedemptionResponse,
  AmountResponse,
  PaymentResponse,
  StripePaymentResponse,
  AlipayPaymentResponse,
  AlipayStatusResponse,
  WechatPaymentResponse,
  WechatStatusResponse,
  BankTransferPayResponse,
  BankTransferOrderResponse,
  BankTransferSubmitResponse,
  BankTransferRequestListResponse,
  BankTransferPendingCountResponse,
  BankTransferApproveRequest,
  BankTransferRejectRequest,
  TopupActionRequest,
  TopupResumeResponse,
  TopupCloseResponse,
  AffiliateCodeResponse,
  AffiliateTransferResponse,
  BillingHistoryResponse,
  CompleteOrderRequest,
  RefundActionResponse,
  RefundRequestListResponse,
  RefundPendingCountResponse,
  ApplyRefundRequest,
  ApproveRefundRequest,
  RejectRefundRequest,
  CreemPaymentRequest,
  CreemPaymentResponse,
  WaffoPaymentRequest,
  WaffoPaymentResponse,
  WaffoPancakePaymentRequest,
  WaffoPancakePaymentResponse,
} from './types'

// ============================================================================
// Wallet API Functions
// ============================================================================

/**
 * Check if API response is successful
 */
export function isApiSuccess(response: ApiResponse): boolean {
  return response.success === true || response.message === 'success'
}

/**
 * Get topup configuration info
 */
export async function getTopupInfo(): Promise<TopupInfoResponse> {
  const res = await api.get('/api/user/topup/info')
  return res.data
}

/**
 * Redeem a topup code
 */
export async function redeemTopupCode(
  request: RedemptionRequest
): Promise<RedemptionResponse> {
  const res = await api.post('/api/user/topup', request)
  return res.data
}

/**
 * Calculate payment amount for regular payment
 */
export async function calculateAmount(
  request: AmountRequest
): Promise<AmountResponse> {
  const res = await api.post('/api/user/amount', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Calculate payment amount for Stripe payment
 */
export async function calculateStripeAmount(
  request: AmountRequest
): Promise<AmountResponse> {
  const res = await api.post('/api/user/stripe/amount', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Calculate payment amount for Waffo payment
 */
export async function calculateWaffoAmount(
  request: AmountRequest
): Promise<AmountResponse> {
  const res = await api.post('/api/user/waffo/amount', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Request regular payment
 */
export async function requestPayment(
  request: PaymentRequest
): Promise<PaymentResponse> {
  const res = await api.post('/api/user/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return {
    ...res.data,
    url: res.data.url || (res as unknown as { url?: string }).url,
  }
}

/**
 * Request Stripe payment
 */
export async function requestStripePayment(
  request: PaymentRequest
): Promise<StripePaymentResponse> {
  const res = await api.post('/api/user/stripe/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * 请求支付宝直连（电脑网站支付）的收银台跳转地址
 */
export async function requestAlipayPayment(
  request: PaymentRequest
): Promise<AlipayPaymentResponse> {
  const res = await api.post('/api/user/alipay/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * 查询支付宝直连订单状态
 */
export async function getAlipayStatus(
  tradeNo: string
): Promise<AlipayStatusResponse> {
  const res = await api.get('/api/user/alipay/status', {
    params: { trade_no: tradeNo },
    skipBusinessError: true,
    disableDuplicate: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * 请求创建微信支付 Native 订单，返回二维码 code_url
 */
export async function requestWechatPayment(
  request: PaymentRequest
): Promise<WechatPaymentResponse> {
  const res = await api.post('/api/user/wechat/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * 查询微信支付订单状态
 */
export async function getWechatStatus(
  tradeNo: string
): Promise<WechatStatusResponse> {
  const res = await api.get('/api/user/wechat/status', {
    params: { trade_no: tradeNo },
    skipBusinessError: true,
    disableDuplicate: true,
  } as Record<string, unknown>)
  return res.data
}

/** 创建公对公转账订单（不调用外部支付接口） */
export async function requestBankTransferPayment(
  request: PaymentRequest
): Promise<BankTransferPayResponse> {
  const res = await api.post('/api/user/bank-transfer/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/** 查询本人公对公订单详情 */
export async function getBankTransferOrder(
  tradeNo: string
): Promise<BankTransferOrderResponse> {
  const res = await api.get(
    `/api/user/bank-transfer/order/${encodeURIComponent(tradeNo)}`,
    {
      skipBusinessError: true,
      disableDuplicate: true,
    } as Record<string, unknown>
  )
  return res.data
}

/** 提交公对公付款信息与回单 */
export async function submitBankTransferOrder(
  formData: FormData
): Promise<BankTransferSubmitResponse> {
  const res = await api.post('/api/user/bank-transfer/submit', formData, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

const bankTransferReceiptMimeTypes = new Set([
  'image/jpeg',
  'image/png',
  'application/pdf',
])

function parseJsonText(text: string): unknown | null {
  const trimmed = text.trim()
  if (!trimmed) return null
  try {
    return JSON.parse(trimmed) as unknown
  } catch {
    return null
  }
}

async function parseJsonBlob(blob: Blob): Promise<unknown | null> {
  try {
    return parseJsonText(await blob.text())
  } catch {
    return null
  }
}

async function requestBankTransferReceiptBlob(
  url: string,
  signal?: AbortSignal
): Promise<Blob> {
  let response
  try {
    response = await api.get<Blob>(url, {
      responseType: 'blob',
      skipBusinessError: true,
      skipErrorHandler: true,
      disableDuplicate: true,
      signal,
    } as Record<string, unknown>)
  } catch (error) {
    const errorData = (error as { response?: { data?: unknown } })?.response
      ?.data
    if (errorData instanceof Blob) {
      const parsed = await parseJsonBlob(errorData)
      if (parsed !== null) throw createServerError(parsed)
      throw new Error('')
    }
    if (errorData && typeof errorData === 'object') {
      throw createServerError(errorData)
    }
    throw error
  }
  const data = response.data
  if (data instanceof Blob) {
    const contentType = data.type.split(';')[0].trim().toLowerCase()
    if (bankTransferReceiptMimeTypes.has(contentType)) return data
    const parsed = await parseJsonBlob(data)
    if (parsed !== null) throw createServerError(parsed)
    throw new Error('')
  }
  if (typeof data === 'string') {
    const parsed = parseJsonText(data)
    if (parsed !== null) throw createServerError(parsed)
    throw new Error('')
  }
  if (data && typeof data === 'object') {
    throw createServerError(data)
  }
  throw new Error('')
}

export function getBankTransferReceiptBlob(
  tradeNo: string,
  signal?: AbortSignal
): Promise<Blob> {
  return requestBankTransferReceiptBlob(
    `/api/user/bank-transfer/receipt/${encodeURIComponent(tradeNo)}`,
    signal
  )
}

export function getAdminBankTransferReceiptBlob(
  tradeNo: string,
  signal?: AbortSignal
): Promise<Blob> {
  return requestBankTransferReceiptBlob(
    `/api/admin/topup/bank-transfer/receipt/${encodeURIComponent(tradeNo)}`,
    signal
  )
}

/** 恢复本人未过期的支付宝/微信待支付订单 */
export async function resumeTopUp(
  request: TopupActionRequest
): Promise<TopupResumeResponse> {
  const res = await api.post('/api/user/topup/resume', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/** 关闭本人待支付的支付宝/微信订单 */
export async function closeTopUp(
  request: TopupActionRequest
): Promise<TopupCloseResponse> {
  const res = await api.post('/api/user/topup/close', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/** 关闭本人未提交审核的公对公订单 */
export async function closeBankTransferOrder(
  request: TopupActionRequest
): Promise<TopupCloseResponse> {
  const res = await api.post('/api/user/bank-transfer/close', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

export async function getBankTransferRequests(
  page: number,
  pageSize: number,
  keyword?: string,
  status?: string
): Promise<BankTransferRequestListResponse> {
  const params = new URLSearchParams({
    p: page.toString(),
    page_size: pageSize.toString(),
  })
  if (keyword) params.append('keyword', keyword)
  if (status) params.append('status', status)
  const res = await api.get(
    `/api/admin/topup/bank-transfer/requests?${params.toString()}`
  )
  return res.data
}

export async function getBankTransferPendingCount(): Promise<BankTransferPendingCountResponse> {
  const res = await api.get('/api/admin/topup/bank-transfer/pending_count')
  return res.data
}

export async function approveBankTransfer(
  request: BankTransferApproveRequest
): Promise<ApiResponse> {
  const res = await api.post('/api/admin/topup/bank-transfer/approve', request)
  return res.data
}

export async function rejectBankTransfer(
  request: BankTransferRejectRequest
): Promise<ApiResponse> {
  const res = await api.post('/api/admin/topup/bank-transfer/reject', request)
  return res.data
}

/**
 * Request Creem payment
 */
export async function requestCreemPayment(
  request: CreemPaymentRequest
): Promise<CreemPaymentResponse> {
  const res = await api.post('/api/user/creem/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Request Waffo payment
 */
export async function requestWaffoPayment(
  request: WaffoPaymentRequest
): Promise<WaffoPaymentResponse> {
  const res = await api.post('/api/user/waffo/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Calculate payment amount for Waffo Pancake payment
 */
export async function calculateWaffoPancakeAmount(
  request: AmountRequest
): Promise<AmountResponse> {
  const res = await api.post('/api/user/waffo-pancake/amount', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Request Waffo Pancake payment
 */
export async function requestWaffoPancakePayment(
  request: WaffoPancakePaymentRequest
): Promise<WaffoPancakePaymentResponse> {
  const res = await api.post('/api/user/waffo-pancake/pay', request, {
    skipBusinessError: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Get affiliate code
 */
export async function getAffiliateCode(): Promise<AffiliateCodeResponse> {
  const res = await api.get('/api/user/aff')
  return res.data
}

/**
 * Transfer affiliate quota to balance
 */
export async function transferAffiliateQuota(
  request: AffiliateTransferRequest
): Promise<AffiliateTransferResponse> {
  const res = await api.post('/api/user/aff_transfer', request)
  return res.data
}

/**
 * Get billing history for current user
 */
export async function getUserBillingHistory(
  page: number,
  pageSize: number,
  keyword?: string,
  refundStatus?: string
): Promise<ApiResponse<BillingHistoryResponse>> {
  const params = new URLSearchParams({
    p: page.toString(),
    page_size: pageSize.toString(),
  })
  if (keyword) {
    params.append('keyword', keyword)
  }
  if (refundStatus) {
    params.append('refund_status', refundStatus)
  }
  const res = await api.get(`/api/user/topup/self?${params.toString()}`)
  return res.data
}

/**
 * Get billing history for all users (admin only)
 */
export async function getAllBillingHistory(
  page: number,
  pageSize: number,
  keyword?: string
): Promise<ApiResponse<BillingHistoryResponse>> {
  const params = new URLSearchParams({
    p: page.toString(),
    page_size: pageSize.toString(),
  })
  if (keyword) {
    params.append('keyword', keyword)
  }
  const res = await api.get(`/api/user/topup?${params.toString()}`)
  return res.data
}

/**
 * Complete a pending order (admin only)
 */
export async function completeOrder(
  request: CompleteOrderRequest
): Promise<ApiResponse> {
  const res = await api.post('/api/user/topup/complete', request)
  return res.data
}

/**
 * Apply for a full refund on an Alipay direct top-up order
 */
export async function applyRefund(
  request: ApplyRefundRequest
): Promise<RefundActionResponse> {
  const res = await api.post('/api/user/topup/refund/apply', request)
  return res.data
}

/**
 * Get refund requests for administrators
 */
export async function getRefundRequests(
  page: number,
  pageSize: number,
  keyword?: string,
  status?: string
): Promise<RefundRequestListResponse> {
  const params = new URLSearchParams({
    p: page.toString(),
    page_size: pageSize.toString(),
  })
  if (keyword) {
    params.append('keyword', keyword)
  }
  if (status) {
    params.append('status', status)
  }
  const res = await api.get(
    `/api/user/topup/refund/requests?${params.toString()}`
  )
  return res.data
}

/**
 * Get the number of pending refund requests
 */
export async function getRefundPendingCount(): Promise<RefundPendingCountResponse> {
  const res = await api.get('/api/user/topup/refund/pending_count')
  return res.data
}

/**
 * Approve, force-approve, or retry a refund request (admin only)
 */
export async function approveRefund(
  request: ApproveRefundRequest
): Promise<RefundActionResponse> {
  const res = await api.post('/api/user/topup/refund/approve', request)
  return res.data
}

/**
 * Reject a pending refund request (admin only)
 */
export async function rejectRefund(
  request: RejectRefundRequest
): Promise<RefundActionResponse> {
  const res = await api.post('/api/user/topup/refund/reject', request)
  return res.data
}
